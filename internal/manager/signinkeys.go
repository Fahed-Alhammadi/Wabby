package manager

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Passkeys of visitors. They are made at the sign-in address and work for every website behind
// it. The checks are the same as for the console (passkeys.go); the keys are not.

type visitorKeyUser struct {
	v     *Visitor
	creds []webauthn.Credential
}

func (u visitorKeyUser) WebAuthnID() []byte                         { return []byte(u.v.ID) }
func (u visitorKeyUser) WebAuthnName() string                       { return u.v.Username }
func (u visitorKeyUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }
func (u visitorKeyUser) WebAuthnDisplayName() string {
	if u.v.Name != "" {
		return u.v.Name
	}
	return u.v.Username
}

func (m *Manager) visitorPasskeys(ctx context.Context, visitorID string) ([]Passkey, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT id, name, rp_id, credential, created_at, last_used_at FROM visitor_passkeys WHERE visitor_id = ? ORDER BY created_at", visitorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Passkey{}
	for rows.Next() {
		var p Passkey
		var raw string
		if err := rows.Scan(&p.ID, &p.Name, &p.RPID, &raw, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		var cred webauthn.Credential
		if json.Unmarshal([]byte(raw), &cred) == nil {
			p.Synced = cred.Flags.BackupState
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// usableKeys counts the passkeys that work at the present address of the sign-in page.
func (m *Manager) usableKeys(ctx context.Context, v *Visitor) (n int) {
	m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM visitor_passkeys WHERE visitor_id = ? AND rp_id = ?", v.ID, m.signInMap(ctx).host).Scan(&n)
	return n
}

func (m *Manager) visitorCreds(ctx context.Context, visitorID string) ([]webauthn.Credential, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT credential FROM visitor_passkeys WHERE visitor_id = ?", visitorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []webauthn.Credential
	for rows.Next() {
		var raw string
		var c webauthn.Credential
		if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &c) == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// ---- signing in ----

func (m *Manager) vPasskeyBegin(c *vctx) error {
	if ae := c.locked(c.addressKey()); ae != nil {
		return ae
	}
	// Anybody can start one, and each is remembered for some minutes.
	if m.visitorTries.takeAll([]loginTry{{key: "visitor-start:" + signInNetwork(c.ip), max: 200}}, 5*time.Minute, 5*time.Minute) > 0 {
		return &apiError{Status: 429, Code: "locked", Message: "Too many tries from your network. Try again in 5 minutes."}
	}
	w, rpID, ae := m.passkeyRP(c.r)
	if ae != nil {
		return ae
	}
	opts, data, err := w.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return err
	}
	return c.ok(map[string]any{"state": m.visitorKeyState.put(passkeyCeremony{data: *data, rpID: rpID}), "publicKey": opts.Response})
}

func (m *Manager) vPasskey(c *vctx) error {
	var in struct {
		State      string
		Credential json.RawMessage
	}
	if err := c.bind(&in); err != nil {
		return err
	}
	if ae := c.locked(c.addressKey()); ae != nil {
		return ae
	}
	ctx := c.r.Context()
	w, rpID, ae := m.passkeyRP(c.r)
	if ae != nil {
		return ae
	}
	cer, ok := m.visitorKeyState.take(in.State)
	if !ok || cer.userID != "" || cer.rpID != rpID {
		return &apiError{Status: 401, Code: "expired", Message: "That took too long. Try again."}
	}
	denied := func(who, why string) error {
		m.visitorTries.fail(c.addressKey(), visitorAttempts*4, visitorLock, visitorLock)
		c.wrong()
		c.audit("login", "denied", why, who, "")
		return &apiError{Status: 401, Code: "bad_credentials", Message: "This passkey is not known here. Use your password, or ask for a new link."}
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(in.Credential)
	if err != nil {
		return denied("passkey", "Passkey answer could not be read")
	}
	var v *Visitor
	var rowID, storedRP string
	_, cred, err := w.ValidatePasskeyLogin(func(rawID, userHandle []byte) (webauthn.User, error) {
		var vid, raw string
		if err := m.db.QueryRowContext(ctx, "SELECT id, visitor_id, rp_id, credential FROM visitor_passkeys WHERE credential_id = ?",
			passkeyKey(rawID)).Scan(&rowID, &vid, &storedRP, &raw); err != nil || vid != string(userHandle) {
			return nil, errors.New("unknown passkey")
		}
		var one webauthn.Credential
		if json.Unmarshal([]byte(raw), &one) != nil {
			return nil, errors.New("unknown passkey")
		}
		var err error
		if v, err = m.visitorBy(ctx, "id", vid); err != nil {
			return nil, errors.New("unknown visitor")
		}
		return visitorKeyUser{v, []webauthn.Credential{one}}, nil
	}, cer.data, parsed)
	switch {
	case err != nil || v == nil || storedRP != rpID:
		who := "passkey"
		if v != nil {
			who = v.Username
		}
		return denied(who, "Passkey refused")
	case v.Disabled:
		return denied(v.Username, "Passkey of a disabled visitor")
	case cred.Authenticator.CloneWarning:
		return denied(v.Username, "Passkey refused: its use counter went backwards, which can mean it was copied")
	}
	m.db.ExecContext(ctx, "UPDATE visitor_passkeys SET credential = ?, last_used_at = ? WHERE id = ?", mustJSON(cred), now(), rowID)
	if err := c.startSession(v, true, "passkey"); err != nil {
		return err
	}
	return c.done()
}

// ---- adding one ----

// beginKey starts making a passkey. purpose ties the answer to what it was started for.
func (c *vctx) beginKey(v *Visitor, creds []webauthn.Credential, purpose string) error {
	w, rpID, ae := c.m.passkeyRP(c.r)
	if ae != nil {
		return ae
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(creds))
	for _, cr := range creds {
		exclude = append(exclude, cr.Descriptor())
	}
	opts, data, err := w.BeginRegistration(visitorKeyUser{v, creds},
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(), UserVerification: protocol.VerificationRequired}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation), webauthn.WithExclusions(exclude))
	if err != nil {
		return err
	}
	return c.ok(map[string]any{"state": c.m.visitorKeyNew.put(passkeyCeremony{data: *data, userID: purpose, rpID: rpID}), "publicKey": opts.Response})
}

// finishKey checks the browser's answer and returns how to store the new passkey.
func (c *vctx) finishKey(v *Visitor, creds []webauthn.Credential, purpose, state, name string, credential json.RawMessage) (func(q querier) error, *apiError) {
	w, rpID, ae := c.m.passkeyRP(c.r)
	if ae != nil {
		return nil, ae
	}
	cer, ok := c.m.visitorKeyNew.take(state)
	if !ok || cer.userID != purpose || cer.rpID != rpID {
		return nil, errBad("That took too long. Start again.")
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(credential)
	if err != nil {
		return nil, errBad("The answer of the browser could not be read. Try again.")
	}
	cred, err := w.CreateCredential(visitorKeyUser{v, creds}, cer.data, parsed)
	if err != nil {
		return nil, errBad("The passkey was not accepted. Try again, or use another device.")
	}
	ctx := c.r.Context()
	return func(q querier) error {
		_, err := q.ExecContext(ctx, `INSERT INTO visitor_passkeys (id, visitor_id, name, credential_id, credential, rp_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			newID(), v.ID, cleanPasskeyName(name), passkeyKey(cred.ID), mustJSON(cred), rpID, now())
		if isUnique(err) {
			return errConflict("This passkey is on an account already.")
		}
		return err
	}, nil
}

func (m *Manager) vPasskeyAddBegin(c *vctx) error {
	var in struct{ Password string }
	if err := c.bind(&in); err != nil {
		return err
	}
	if ae := c.confirm(in.Password); ae != nil {
		return ae
	}
	creds, err := m.visitorCreds(c.r.Context(), c.v.ID)
	if err != nil {
		return err
	}
	if len(creds) >= maxPasskeysPerUser {
		return errConflict("You have %d passkeys, which is the most there can be. Remove one first.", maxPasskeysPerUser)
	}
	return c.beginKey(c.v, creds, "add:"+c.sess.ID)
}

func (m *Manager) vPasskeyAdd(c *vctx) error {
	var in struct {
		State, Name string
		Credential  json.RawMessage
	}
	if err := c.bind(&in); err != nil {
		return err
	}
	creds, err := m.visitorCreds(c.r.Context(), c.v.ID)
	if err != nil {
		return err
	}
	store, ae := c.finishKey(c.v, creds, "add:"+c.sess.ID, in.State, in.Name, in.Credential)
	if ae != nil {
		return ae
	}
	if err := c.change(func(tx *sql.Tx) error { return store(tx) }); err != nil {
		return err
	}
	c.audit("passkey", "ok", "Passkey added", c.v.Username, c.v.ID)
	return c.ok(map[string]bool{"ok": true})
}

func (m *Manager) vPasskeyDelete(c *vctx) error {
	ctx := c.r.Context()
	if ae := c.fresh(); ae != nil {
		return ae
	}
	if c.v.Passkeys <= 1 {
		if !c.v.HasPassword {
			return errConflict("This is your only way to sign in. Set a password first.")
		}
		if m.settings(ctx).SignIn.RequireSecondFactor && !c.v.TOTPEnabled {
			return errConflict("A second factor is required here. Turn on two-factor codes first.")
		}
	}
	if err := c.change(func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM visitor_passkeys WHERE id = ? AND visitor_id = ?", c.r.PathValue("id"), c.v.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errMissing
		}
		return nil
	}); err != nil {
		return err
	}
	c.audit("passkey", "ok", "Passkey removed", c.v.Username, c.v.ID)
	return c.ok(map[string]bool{"ok": true})
}

// ---- with an invitation ----

func (m *Manager) vInvitePasskeyBegin(c *vctx) error {
	var in struct{ Token string }
	if err := c.bind(&in); err != nil {
		return err
	}
	v, _, ae := c.invited(in.Token)
	if ae != nil {
		return ae
	}
	return c.beginKey(v, nil, "invite:"+sha256hex(in.Token))
}

func (m *Manager) vInvitePasskey(c *vctx) error {
	var in struct {
		Token, State, Name string
		Credential         json.RawMessage
	}
	if err := c.bind(&in); err != nil {
		return err
	}
	v, _, ae := c.invited(in.Token)
	if ae != nil {
		return ae
	}
	store, ae := c.finishKey(v, nil, "invite:"+sha256hex(in.Token), in.State, in.Name, in.Credential)
	if ae != nil {
		return ae
	}
	if err := m.useInvite(c.r.Context(), in.Token, v, func(tx *sql.Tx) error { return store(tx) }); err != nil {
		return err
	}
	c.audit("setup", "ok", "Sign-in set up with a passkey", v.Username, v.ID)
	v, err := m.visitorBy(c.r.Context(), "id", v.ID)
	if err != nil {
		return err
	}
	if err := c.startSession(v, true, "link"); err != nil {
		return err
	}
	return c.done()
}
