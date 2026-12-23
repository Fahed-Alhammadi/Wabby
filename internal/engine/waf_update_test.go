package engine

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/wabby/internal/config"
)

// An exclusion is written the way the address is sent, so one with an encoded space must match.
func TestExclusionMatchesTheAddressAsSent(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	p := profile("std", "block")
	attack := "?q=%3Cscript%3Ealert(1)%3C/script%3E"
	te.apply(shieldSnapshot(te, up.URL, p, nil))
	if resp, _ := te.get("http://s.test/my%20files/a" + attack); resp.StatusCode != 403 {
		t.Fatalf("the attack without an exclusion: %d", resp.StatusCode)
	}
	for _, id := range []int{941100, 941110, 941160, 941390, 949110} {
		p.WAF.Exclusions = append(p.WAF.Exclusions, config.WAFExclusion{RuleID: id, PathPrefix: "/my%20files/"})
	}
	te.apply(shieldSnapshot(te, up.URL, p, nil))
	if resp, _ := te.get("http://s.test/my%20files/a" + attack); resp.StatusCode != 200 {
		t.Errorf("inside the exclusion: %d", resp.StatusCode)
	}
	if resp, _ := te.get("http://s.test/other/a" + attack); resp.StatusCode != 403 {
		t.Errorf("outside the exclusion: %d", resp.StatusCode)
	}
}

// A folder of many small files is sent as one form. That is no attack.
func TestUploadOfManyFilesPasses(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	te.apply(shieldSnapshot(te, up.URL, profile("std", "block"), nil))
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for i := range 200 {
		w, _ := form.CreateFormFile("file", fmt.Sprintf("photo-%d.txt", i))
		w.Write([]byte("hello"))
	}
	form.Close()
	if resp, _ := te.do("POST", "http://s.test/upload", &body, "Content-Type", form.FormDataContentType(), "User-Agent", "Mozilla/5.0"); resp.StatusCode != 200 {
		t.Errorf("200 files in one form: %d", resp.StatusCode)
	}
}

func manyValues(n int, format, sep string) string {
	list := make([]string, n)
	for i := range list {
		list[i] = fmt.Sprintf(format, i)
	}
	return strings.Join(list, sep)
}

// Only so many values are read. What comes after them must not pass unseen.
func TestFillerDoesNotHideAnAttack(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	attack := "q=%3Cscript%3Ealert(1)%3C/script%3E"
	hidden := "http://s.test/?" + manyValues(maxArguments, "a%d=1", "&") + "&" + attack
	form := manyValues(maxArguments, "a%d=1", "&") + "&" + attack
	te.apply(shieldSnapshot(te, up.URL, profile("std", "block"), nil))
	if resp, _ := te.get(hidden, "User-Agent", "Mozilla/5.0"); resp.StatusCode != 400 {
		t.Errorf("attack behind filler in the address: %d", resp.StatusCode)
	}
	if resp, _ := te.do("POST", "http://s.test/", strings.NewReader(form), "Content-Type", "application/x-www-form-urlencoded", "User-Agent", "Mozilla/5.0"); resp.StatusCode != 400 {
		t.Errorf("attack behind filler in a form: %d", resp.StatusCode)
	}
	var messages []string
	for _, e := range te.events.after(0, 0) {
		messages = append(messages, e.Message)
	}
	if all := strings.Join(messages, "\n"); !strings.Contains(all, "Too many values in the address") || !strings.Contains(all, "Too many values in the request body") {
		t.Errorf("the events do not say why: %q", messages)
	}
	// Monitor mode lets it through and says so.
	te.apply(shieldSnapshot(te, up.URL, profile("std", "detect"), nil))
	before := eventsOf(te, "waf")
	if resp, _ := te.get(hidden, "User-Agent", "Mozilla/5.0"); resp.StatusCode != 200 || eventsOf(te, "waf") != before+1 {
		t.Errorf("monitor mode: %d, %d new events", resp.StatusCode, eventsOf(te, "waf")-before)
	}
}

// A calendar sync, a bulk change through an API and a long settings form are normal requests.
func TestLongButNormalRequestsPass(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	te.apply(shieldSnapshot(te, up.URL, profile("std", "block"), nil))
	const n = 1500
	for _, x := range []struct{ name, method, ctype, body string }{
		{"form", "POST", "application/x-www-form-urlencoded", manyValues(n, "field%d=1", "&")},
		{"JSON", "POST", "application/json", "[" + manyValues(n, "%d", ",") + "]"},
		{"calendar", "REPORT", "application/xml", `<c:calendar-multiget xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:d="DAV:">` + manyValues(n, "<d:href>/c/%d.ics</d:href>", "") + "</c:calendar-multiget>"},
	} {
		if resp, _ := te.do(x.method, "http://s.test/app", strings.NewReader(x.body), "Content-Type", x.ctype, "User-Agent", "Mozilla/5.0"); resp.StatusCode != 200 {
			t.Errorf("%s with %d values: %d", x.name, n, resp.StatusCode)
		}
	}
}

// A file name that only some apps would find must not slip past the upload rules.
func TestHiddenUploadNamesAreRefused(t *testing.T) {
	te := newTestEngine(t)
	up := echoUpstream(t)
	te.apply(shieldSnapshot(te, up.URL, profile("std", "block"), nil))
	send := func(disposition string) int {
		body := "--x\r\nContent-Disposition: form-data; " + disposition + "\r\nContent-Type: text/plain\r\n\r\nhello\r\n--x--\r\n"
		resp, _ := te.do("POST", "http://s.test/upload", strings.NewReader(body), "Content-Type", "multipart/form-data; boundary=x", "User-Agent", "Mozilla/5.0")
		return resp.StatusCode
	}
	for disposition, want := range map[string]int{
		`name="file"; filename="holiday photo.jpg"`:                        200,
		`name="file"; filename="cafe.txt"; filename*=UTF-8''caf%C3%A9.txt`: 200,
		`name="a; filename=shell.php; "`:                                   400,
		`name="file"; filename="a.txt"; filename*=ibm037''%A2%88`:          400,
	} {
		if got := send(disposition); got != want {
			t.Errorf("%s: %d, want %d", disposition, got, want)
		}
	}
}
