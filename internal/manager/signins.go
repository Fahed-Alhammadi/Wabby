package manager

// setupRoutes are all a session may use while its owner still has to set up two-factor codes.
// Signing out is public already.
var setupRoutes = map[string]bool{
	"GET /auth/me":           true,
	"POST /auth/totp/setup":  true,
	"POST /auth/totp/enable": true,
}

// twoFactorApplies says whether the rule in the settings (off, admins, everyone) asks this
// person for a second factor.
func twoFactorApplies(rule string, u *User) bool {
	return rule == "everyone" || rule == "admins" && u.Role == roleAdmin
}

// needsTwoFactorSetup says whether a session is limited to setting up two-factor codes: the
// person signed in with nothing but a password. A passkey is checked on the device, and single
// sign-on is the business of the identity provider.
func needsTwoFactorSetup(rule string, s *session, u *User) bool {
	return twoFactorApplies(rule, u) && !u.TOTPEnabled && (s.Method == "password" || s.Method == "")
}
