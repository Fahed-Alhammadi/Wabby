package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// A release can come from a ZIP file Wabby downloads itself, for instance a GitHub Release
// asset that a CI workflow built. Only HTTPS, never this machine or a link-local address
// (cloud metadata services live there), and never more than the upload limit.

type zipFromURL struct {
	URL      string `json:"url"`
	Token    string `json:"token"`
	Note     string `json:"note"`
	Activate bool   `json:"activate"`
}

func checkZipURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("enter an https:// address")
	}
	if u.User != nil {
		return nil, errors.New("leave the username and password out of the address; use the token field")
	}
	return u, nil
}

// refusedAddress is an address a download may not reach.
func refusedAddress(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

func (m *Manager) zipHTTP() *http.Client {
	if m.zipClient != nil {
		return m.zipClient
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, _ := net.SplitHostPort(address)
		if ip := net.ParseIP(host); ip == nil || refusedAddress(ip) {
			return fmt.Errorf("the address %s may not be used for downloads", host)
		}
		return nil
	}}
	return &http.Client{
		Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 60 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" {
				return errors.New("a redirect left HTTPS")
			}
			return nil
		},
	}
}

// downloadZip fetches the file into Wabby's own temporary folder. The token goes only to the
// first host: Go drops the Authorization header when a redirect leads elsewhere (GitHub sends
// asset downloads on to its storage service).
func (m *Manager) downloadZip(ctx context.Context, u *url.URL, token string, limit int64) (*os.File, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	// GitHub's API address for a release asset answers with the file only when asked for it.
	req.Header.Set("Accept", "application/octet-stream, application/zip;q=0.9, */*;q=0.1")
	req.Header.Set("User-Agent", "Wabby")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := m.zipHTTP().Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("the server answered %s", res.Status)
	}
	if res.ContentLength > limit {
		return nil, 0, fmt.Errorf("the file is larger than the upload limit (%d MB)", limit>>20)
	}
	tmp, err := os.CreateTemp(filepath.Join(m.opt.DataDir, "tmp"), "download-*.zip")
	if err != nil {
		return nil, 0, err
	}
	size, err := io.Copy(tmp, io.LimitReader(res.Body, limit+1))
	if err == nil && size > limit {
		err = fmt.Errorf("the file is larger than the upload limit (%d MB)", limit>>20)
	}
	if err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return nil, 0, err
	}
	return tmp, size, nil
}

// startZipDownload turns a downloaded ZIP into a release, as a job so a slow download does not
// hold a request open.
func (m *Manager) startZipDownload(ctx context.Context, siteID, author string, in zipFromURL) (*Job, *apiError) {
	u, err := checkZipURL(in.URL)
	if err != nil {
		return nil, errInvalid([]fieldError{{"url", strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + "."}}, "The address is not valid.")
	}
	s, lerr := loadRes[SiteRes](m, ctx, kindSite, siteID)
	if lerr != nil {
		return nil, errMissing
	}
	limit := int64(m.settings(ctx).UploadMaxMB) << 20
	note := truncate(strings.TrimSpace(in.Note), 200)
	if note == "" {
		note = truncate(lastPart(u), 200)
	}
	shown := u.Redacted()
	if i := strings.IndexByte(shown, '?'); i >= 0 {
		shown = shown[:i] // a signed address carries its key in the query
	}
	job, jerr := m.startJob("deploy.url", siteID, author, "", func(ctx context.Context, j *jobRun) error {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		j.logf("Downloading %s", shown)
		j.progress(10, "Downloading the ZIP file")
		tmp, size, err := m.downloadZip(ctx, u, in.Token, limit)
		if err != nil {
			msg := err.Error()
			if in.Token != "" {
				msg = strings.ReplaceAll(msg, in.Token, "***")
			}
			return fmt.Errorf("the download failed: %s", msg)
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		j.logf("Downloaded %d bytes", size)
		j.progress(60, "Creating the release")
		n, err := m.newRelease(ctx, siteID, author, note, "url", func(dst string) error { return extractZip(tmp, size, dst, limit*10) })
		if err != nil {
			return fmt.Errorf("the release could not be created: %v", err)
		}
		j.logf("Release %d created", n)
		if in.Activate {
			j.progress(90, "Making the release live")
			if err := m.activateRelease(ctx, siteID, n); err != nil {
				return fmt.Errorf("release %d was created but could not be made live: %v", n, err)
			}
			j.logf("Release %d is live", n)
		}
		m.notify(ctx, "info", "deploy", fmt.Sprintf("%s deployed (release %d)", s.Name, n), "From "+shown, "")
		return nil
	})
	if jerr != nil {
		return nil, errUnavailable("The download could not be started: %v", jerr)
	}
	return job, nil
}

// lastPart is the last part of an address, used as the release note when none is given.
func lastPart(u *url.URL) string {
	p := strings.TrimRight(u.Path, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	if p == "" {
		return u.Host
	}
	return p
}
