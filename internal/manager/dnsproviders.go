package manager

import (
	"errors"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/challenge/dns01"
	"github.com/go-acme/lego/v4/providers/dns/azuredns"
	"github.com/go-acme/lego/v4/providers/dns/bunny"
	"github.com/go-acme/lego/v4/providers/dns/cloudflare"
	"github.com/go-acme/lego/v4/providers/dns/cloudns"
	"github.com/go-acme/lego/v4/providers/dns/desec"
	"github.com/go-acme/lego/v4/providers/dns/digitalocean"
	"github.com/go-acme/lego/v4/providers/dns/dnsimple"
	"github.com/go-acme/lego/v4/providers/dns/duckdns"
	"github.com/go-acme/lego/v4/providers/dns/dynu"
	"github.com/go-acme/lego/v4/providers/dns/gandiv5"
	"github.com/go-acme/lego/v4/providers/dns/gcloud"
	"github.com/go-acme/lego/v4/providers/dns/godaddy"
	"github.com/go-acme/lego/v4/providers/dns/hetzner"
	"github.com/go-acme/lego/v4/providers/dns/hostinger"
	"github.com/go-acme/lego/v4/providers/dns/httpreq"
	"github.com/go-acme/lego/v4/providers/dns/infomaniak"
	"github.com/go-acme/lego/v4/providers/dns/inwx"
	"github.com/go-acme/lego/v4/providers/dns/ionos"
	"github.com/go-acme/lego/v4/providers/dns/linode"
	"github.com/go-acme/lego/v4/providers/dns/namecheap"
	"github.com/go-acme/lego/v4/providers/dns/namedotcom"
	"github.com/go-acme/lego/v4/providers/dns/netcup"
	"github.com/go-acme/lego/v4/providers/dns/njalla"
	"github.com/go-acme/lego/v4/providers/dns/ovh"
	"github.com/go-acme/lego/v4/providers/dns/porkbun"
	"github.com/go-acme/lego/v4/providers/dns/rfc2136"
	"github.com/go-acme/lego/v4/providers/dns/route53"
	"github.com/go-acme/lego/v4/providers/dns/scaleway"
	"github.com/go-acme/lego/v4/providers/dns/spaceship"
	"github.com/go-acme/lego/v4/providers/dns/vultr"
)

// dnsField is one value a DNS provider needs. The field with the key "token" is stored in the
// provider's "token"; every other field is stored under "credentials".
type dnsField struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Secret      bool   `json:"secret"`
	Optional    bool   `json:"optional"`
	Hint        string `json:"hint,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
}

// dnsProviderType describes a DNS service Wabby can add the validation record at.
type dnsProviderType struct {
	ID     string     `json:"id"`
	Label  string     `json:"label"`
	Note   string     `json:"note,omitempty"`
	Fields []dnsField `json:"fields"`
	build  func(v map[string]string) (challenge.Provider, error)
	// online marks a provider whose setup already contacts the service (Azure looks up its
	// zones), so it cannot be built in a test without the network.
	online bool
}

// solver builds the provider from plain values. It refuses when a required value is missing:
// some libraries would otherwise fall back to credentials found on the machine (an instance
// role on AWS, for example), which is never what was configured here.
func (t *dnsProviderType) solver(v map[string]string) (challenge.Provider, error) {
	for _, fd := range t.Fields {
		if !fd.Optional && v[fd.Key] == "" {
			return nil, errors.New("the " + lowerFirst(fd.Label) + " of this DNS provider is missing")
		}
	}
	return t.build(v)
}

func tokenField(label string) []dnsField {
	return []dnsField{{Key: "token", Label: label, Secret: true}}
}

// dnsProviderTypes is the list offered in the interface, in alphabetical order after Cloudflare.
var dnsProviderTypes = sortDNSTypes([]dnsProviderType{
	{ID: "cloudflare", Label: "Cloudflare", Fields: tokenField("API token"),
		Note: "Create a token with the \"Edit zone DNS\" template, limited to the zones Wabby needs.",
		build: func(v map[string]string) (challenge.Provider, error) {
			c := cloudflare.NewDefaultConfig()
			c.AuthToken = v["token"]
			return cloudflare.NewDNSProviderConfig(c)
		}},
	{ID: "route53", Label: "Amazon Route 53",
		Note: "Use an IAM user that may only change records in the hosted zones Wabby needs.",
		Fields: []dnsField{
			{Key: "accessKeyId", Label: "Access key ID"},
			{Key: "secretAccessKey", Label: "Secret access key", Secret: true},
			{Key: "region", Label: "Region", Optional: true, Placeholder: "us-east-1"},
			{Key: "hostedZoneId", Label: "Hosted zone ID", Optional: true, Hint: "Leave empty to let Wabby find the zone by the domain name."},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := route53.NewDefaultConfig()
			c.AccessKeyID, c.SecretAccessKey, c.HostedZoneID = v["accessKeyId"], v["secretAccessKey"], v["hostedZoneId"]
			c.Region = v["region"]
			if c.Region == "" {
				c.Region = "us-east-1"
			}
			return route53.NewDNSProviderConfig(c)
		}},
	{ID: "azuredns", Label: "Azure DNS", online: true,
		Note: "Use an app registration (service principal) with the \"DNS Zone Contributor\" role on the zone.",
		Fields: []dnsField{
			{Key: "tenantId", Label: "Tenant ID"},
			{Key: "clientId", Label: "Client ID"},
			{Key: "clientSecret", Label: "Client secret", Secret: true},
			{Key: "subscriptionId", Label: "Subscription ID"},
			{Key: "resourceGroup", Label: "Resource group"},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := azuredns.NewDefaultConfig()
			c.AuthMethod = "env"
			c.TenantID, c.ClientID, c.ClientSecret = v["tenantId"], v["clientId"], v["clientSecret"]
			c.SubscriptionID, c.ResourceGroup = v["subscriptionId"], v["resourceGroup"]
			return azuredns.NewDNSProviderConfig(c)
		}},
	{ID: "bunny", Label: "Bunny", Fields: tokenField("API key"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := bunny.NewDefaultConfig()
			c.APIKey = v["token"]
			return bunny.NewDNSProviderConfig(c)
		}},
	{ID: "cloudns", Label: "ClouDNS",
		Fields: []dnsField{{Key: "authId", Label: "Auth ID"}, {Key: "authPassword", Label: "Auth password", Secret: true}},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := cloudns.NewDefaultConfig()
			c.AuthID, c.AuthPassword = v["authId"], v["authPassword"]
			return cloudns.NewDNSProviderConfig(c)
		}},
	{ID: "desec", Label: "deSEC", Fields: tokenField("Token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := desec.NewDefaultConfig()
			c.Token = v["token"]
			return desec.NewDNSProviderConfig(c)
		}},
	{ID: "digitalocean", Label: "DigitalOcean", Fields: tokenField("API token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := digitalocean.NewDefaultConfig()
			c.AuthToken = v["token"]
			return digitalocean.NewDNSProviderConfig(c)
		}},
	{ID: "dnsimple", Label: "DNSimple", Fields: tokenField("Access token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := dnsimple.NewDefaultConfig()
			c.AccessToken = v["token"]
			return dnsimple.NewDNSProviderConfig(c)
		}},
	{ID: "duckdns", Label: "Duck DNS", Fields: tokenField("Token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := duckdns.NewDefaultConfig()
			c.Token = v["token"]
			return duckdns.NewDNSProviderConfig(c)
		}},
	{ID: "dynu", Label: "Dynu", Fields: tokenField("API key"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := dynu.NewDefaultConfig()
			c.APIKey = v["token"]
			return dynu.NewDNSProviderConfig(c)
		}},
	{ID: "gandiv5", Label: "Gandi", Fields: tokenField("Personal access token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := gandiv5.NewDefaultConfig()
			c.PersonalAccessToken = v["token"]
			return gandiv5.NewDNSProviderConfig(c)
		}},
	{ID: "godaddy", Label: "GoDaddy",
		Fields: []dnsField{{Key: "apiKey", Label: "API key", Secret: true}, {Key: "apiSecret", Label: "API secret", Secret: true}},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := godaddy.NewDefaultConfig()
			c.APIKey, c.APISecret = v["apiKey"], v["apiSecret"]
			return godaddy.NewDNSProviderConfig(c)
		}},
	{ID: "gcloud", Label: "Google Cloud DNS",
		Note:   "Use a service account with the \"DNS Administrator\" role. Paste the whole JSON key file.",
		Fields: []dnsField{{Key: "serviceAccountKey", Label: "Service account key (JSON)", Secret: true}},
		build: func(v map[string]string) (challenge.Provider, error) {
			return gcloud.NewDNSProviderServiceAccountKey([]byte(v["serviceAccountKey"]))
		}},
	{ID: "hetzner", Label: "Hetzner", Fields: tokenField("API token"),
		Note: "A token of the Hetzner Cloud project that holds the DNS zone, with read and write access.",
		build: func(v map[string]string) (challenge.Provider, error) {
			c := hetzner.NewDefaultConfig()
			c.APIToken = v["token"]
			return hetzner.NewDNSProviderConfig(c)
		}},
	{ID: "hostinger", Label: "Hostinger", Fields: tokenField("API token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := hostinger.NewDefaultConfig()
			c.APIToken = v["token"]
			return hostinger.NewDNSProviderConfig(c)
		}},
	{ID: "infomaniak", Label: "Infomaniak", Fields: tokenField("Access token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := infomaniak.NewDefaultConfig()
			c.AccessToken = v["token"]
			return infomaniak.NewDNSProviderConfig(c)
		}},
	{ID: "inwx", Label: "INWX",
		Fields: []dnsField{
			{Key: "username", Label: "User name"},
			{Key: "password", Label: "Password", Secret: true},
			{Key: "sharedSecret", Label: "Two-factor shared secret", Secret: true, Optional: true, Hint: "Only if the account uses two-factor sign-in."},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := inwx.NewDefaultConfig()
			c.Username, c.Password, c.SharedSecret = v["username"], v["password"], v["sharedSecret"]
			return inwx.NewDNSProviderConfig(c)
		}},
	{ID: "ionos", Label: "IONOS", Fields: tokenField("API key"),
		Note: "The key has two parts. Enter them as prefix.secret, with a dot between them.",
		build: func(v map[string]string) (challenge.Provider, error) {
			c := ionos.NewDefaultConfig()
			c.APIKey = v["token"]
			return ionos.NewDNSProviderConfig(c)
		}},
	{ID: "linode", Label: "Linode (Akamai)", Fields: tokenField("API token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := linode.NewDefaultConfig()
			c.Token = v["token"]
			return linode.NewDNSProviderConfig(c)
		}},
	{ID: "namedotcom", Label: "Name.com",
		Fields: []dnsField{{Key: "username", Label: "User name"}, {Key: "token", Label: "API token", Secret: true}},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := namedotcom.NewDefaultConfig()
			c.Username, c.APIToken = v["username"], v["token"]
			return namedotcom.NewDNSProviderConfig(c)
		}},
	{ID: "namecheap", Label: "Namecheap",
		Note: "Namecheap only accepts requests from addresses on the account's allow list. Add the public address of this server there.",
		Fields: []dnsField{
			{Key: "apiUser", Label: "API user"},
			{Key: "apiKey", Label: "API key", Secret: true},
			{Key: "clientIp", Label: "Public address of this server", Optional: true, Placeholder: "203.0.113.10", Hint: "Leave empty to let Wabby look it up."},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := namecheap.NewDefaultConfig()
			c.APIUser, c.APIKey, c.ClientIP = v["apiUser"], v["apiKey"], v["clientIp"]
			return namecheap.NewDNSProviderConfig(c)
		}},
	{ID: "netcup", Label: "netcup",
		Fields: []dnsField{
			{Key: "customer", Label: "Customer number"},
			{Key: "apiKey", Label: "API key", Secret: true},
			{Key: "apiPassword", Label: "API password", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := netcup.NewDefaultConfig()
			c.Customer, c.Key, c.Password = v["customer"], v["apiKey"], v["apiPassword"]
			return netcup.NewDNSProviderConfig(c)
		}},
	{ID: "njalla", Label: "Njalla", Fields: tokenField("API token"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := njalla.NewDefaultConfig()
			c.Token = v["token"]
			return njalla.NewDNSProviderConfig(c)
		}},
	{ID: "ovh", Label: "OVH",
		Fields: []dnsField{
			{Key: "endpoint", Label: "API endpoint", Optional: true, Placeholder: "ovh-eu", Hint: "ovh-eu, ovh-ca or ovh-us. Empty means ovh-eu."},
			{Key: "applicationKey", Label: "Application key"},
			{Key: "applicationSecret", Label: "Application secret", Secret: true},
			{Key: "consumerKey", Label: "Consumer key", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := ovh.NewDefaultConfig()
			if v["endpoint"] != "" {
				c.APIEndpoint = v["endpoint"]
			}
			c.ApplicationKey, c.ApplicationSecret, c.ConsumerKey = v["applicationKey"], v["applicationSecret"], v["consumerKey"]
			return ovh.NewDNSProviderConfig(c)
		}},
	{ID: "porkbun", Label: "Porkbun",
		Fields: []dnsField{{Key: "apiKey", Label: "API key", Secret: true}, {Key: "secretApiKey", Label: "Secret API key", Secret: true}},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := porkbun.NewDefaultConfig()
			c.APIKey, c.SecretAPIKey = v["apiKey"], v["secretApiKey"]
			return porkbun.NewDNSProviderConfig(c)
		}},
	{ID: "scaleway", Label: "Scaleway",
		Fields: []dnsField{
			{Key: "token", Label: "Secret key", Secret: true},
			{Key: "projectId", Label: "Project ID", Optional: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := scaleway.NewDefaultConfig()
			c.Token, c.ProjectID = v["token"], v["projectId"]
			return scaleway.NewDNSProviderConfig(c)
		}},
	{ID: "spaceship", Label: "Spaceship",
		Fields: []dnsField{{Key: "apiKey", Label: "API key", Secret: true}, {Key: "apiSecret", Label: "API secret", Secret: true}},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := spaceship.NewDefaultConfig()
			c.APIKey, c.APISecret = v["apiKey"], v["apiSecret"]
			return spaceship.NewDNSProviderConfig(c)
		}},
	{ID: "vultr", Label: "Vultr", Fields: tokenField("API key"),
		build: func(v map[string]string) (challenge.Provider, error) {
			c := vultr.NewDefaultConfig()
			c.APIKey = v["token"]
			return vultr.NewDNSProviderConfig(c)
		}},
	{ID: "rfc2136", Label: "Own DNS server (RFC 2136 update)",
		Note: "For BIND, Knot, PowerDNS and other servers that accept signed dynamic updates.",
		Fields: []dnsField{
			{Key: "nameserver", Label: "Name server", Placeholder: "ns1.example.com:53"},
			{Key: "tsigKey", Label: "TSIG key name", Placeholder: "wabby."},
			{Key: "tsigSecret", Label: "TSIG secret", Secret: true},
			{Key: "tsigAlgorithm", Label: "TSIG algorithm", Optional: true, Placeholder: "hmac-sha256.", Hint: "Empty means hmac-sha256."},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			c := rfc2136.NewDefaultConfig()
			c.Nameserver, c.TSIGKey, c.TSIGSecret = v["nameserver"], v["tsigKey"], v["tsigSecret"]
			c.TSIGAlgorithm = v["tsigAlgorithm"]
			if c.TSIGAlgorithm == "" {
				c.TSIGAlgorithm = "hmac-sha256."
			}
			if !strings.HasSuffix(c.TSIGAlgorithm, ".") {
				c.TSIGAlgorithm += "."
			}
			return rfc2136.NewDNSProviderConfig(c)
		}},
	{ID: "httpreq", Label: "Own script (HTTP request)",
		Note: "Wabby sends POST requests to /present and /cleanup under this address with fqdn and value as JSON. Use it for a provider that is not in the list.",
		Fields: []dnsField{
			{Key: "endpoint", Label: "Address", Placeholder: "https://dns-hook.example.com"},
			{Key: "username", Label: "User name", Optional: true},
			{Key: "password", Label: "Password", Secret: true, Optional: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			u, err := parseHookURL(v["endpoint"])
			if err != nil {
				return nil, err
			}
			c := httpreq.NewDefaultConfig()
			c.Endpoint, c.Username, c.Password = u, v["username"], v["password"]
			return httpreq.NewDNSProviderConfig(c)
		}},
})

// sortDNSTypes keeps Cloudflare first (it was the only one before) and the two "own" entries
// last, with the rest by name.
func sortDNSTypes(in []dnsProviderType) []dnsProviderType {
	rank := func(t dnsProviderType) int {
		switch t.ID {
		case "cloudflare":
			return 0
		case "rfc2136":
			return 2
		case "httpreq":
			return 3
		}
		return 1
	}
	sort.SliceStable(in, func(i, j int) bool {
		if rank(in[i]) != rank(in[j]) {
			return rank(in[i]) < rank(in[j])
		}
		return strings.ToLower(in[i].Label) < strings.ToLower(in[j].Label)
	})
	return in
}

func dnsTypeByID(id string) *dnsProviderType {
	for i := range dnsProviderTypes {
		if dnsProviderTypes[i].ID == id {
			return &dnsProviderTypes[i]
		}
	}
	return nil
}

// dnsSecretPaths lists every place in a stored DNS provider that holds a sealed value.
func dnsSecretPaths() []string {
	seen := map[string]bool{"token": true}
	out := []string{"token"}
	for _, t := range dnsProviderTypes {
		for _, f := range t.Fields {
			if f.Secret && !seen[f.Key] {
				seen[f.Key] = true
				out = append(out, "credentials."+f.Key)
			}
		}
	}
	return out
}

func parseHookURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("the address must start with http:// or https://")
	}
	return u, nil
}

// checkDNSProvider validates the fields of d for its type and drops values of other types.
// Secret values are already sealed here, so only their presence is checked.
func checkDNSProvider(d *DNSProviderRes, f *[]fieldError) {
	t := dnsTypeByID(d.Type)
	if t == nil {
		*f = append(*f, fe("type", "Choose a DNS provider from the list."))
		return
	}
	creds := map[string]string{}
	token := ""
	for _, fd := range t.Fields {
		name, val := "credentials."+fd.Key, d.Credentials[fd.Key]
		if fd.Key == "token" {
			name, val = "token", d.Token
		}
		if !fd.Secret {
			val = strings.TrimSpace(val)
		}
		if val == "" {
			if !fd.Optional {
				*f = append(*f, fe(name, "Enter the %s.", lowerFirst(fd.Label)))
			}
			continue
		}
		if len(val) > 16384 {
			*f = append(*f, fe(name, "This value is too long."))
			continue
		}
		if fd.Key == "token" {
			token = val
		} else {
			creds[fd.Key] = val
		}
	}
	if t.ID == "httpreq" && creds["endpoint"] != "" {
		if _, err := parseHookURL(creds["endpoint"]); err != nil {
			*f = append(*f, fe("credentials.endpoint", "The address must start with http:// or https://."))
		}
	}
	d.Token, d.Credentials = token, creds
}

func lowerFirst(s string) string {
	if len(s) > 1 && s[1] >= 'A' && s[1] <= 'Z' {
		return s // an abbreviation such as "API key" or "TSIG secret"
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// dnsSolver builds the lego provider for a stored DNS provider, with its secrets opened. No error of it tells them.
func (m *Manager) dnsSolver(p *DNSProviderRes) (challenge.Provider, error) {
	t := dnsTypeByID(p.Type)
	if t == nil {
		return nil, errors.New("this version of Wabby does not know the provider type " + p.Type)
	}
	v := map[string]string{}
	for _, fd := range t.Fields {
		val := p.Credentials[fd.Key]
		if fd.Key == "token" {
			val = p.Token
		}
		if fd.Secret {
			open, err := m.unseal(val)
			if err != nil {
				return nil, errors.New("the stored " + lowerFirst(fd.Label) + " cannot be read; enter it again")
			}
			val = open
		}
		v[fd.Key] = val
	}
	hide := t.hider(v)
	provider, err := t.solver(v)
	if err != nil {
		return nil, errors.New(hide.Replace(err.Error()))
	}
	quiet := quietDNS{provider, hide}
	if s, ok := provider.(sequentialDNS); ok {
		return quietSequentialDNS{quiet, s}, nil
	}
	return quiet, nil
}

// hider takes the secrets of a DNS provider out of a text, as they are and as they stand in an address.
func (t *dnsProviderType) hider(v map[string]string) *strings.Replacer {
	var pairs []string
	if u, err := parseHookURL(v["endpoint"]); err == nil { // the address of an own script may hold a secret
		if name := u.User.Username(); u.User != nil {
			pairs = append(pairs, u.User.String()+"@", "", name+":***@", "") // the second is how Go shows it
		}
		if p := strings.TrimRight(u.JoinPath().EscapedPath(), "/"); p != "" {
			pairs = append(pairs, u.Host+p, u.Host+"/***")
		}
		if u.RawQuery != "" {
			pairs = append(pairs, "?"+u.RawQuery, "")
		}
	}
	var forms []string
	for _, fd := range t.Fields {
		if s := v[fd.Key]; fd.Secret && s != "" {
			forms = append(forms, s, url.QueryEscape(s), url.PathEscape(s))
		}
	}
	// The longest first, or a short one could leave a part of a long one behind.
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	for _, s := range forms {
		pairs = append(pairs, s, "***")
	}
	return strings.NewReplacer(pairs...)
}

// quietDNS is a DNS provider whose errors tell no secrets. Some services want them in the address, and an
// error names the address. Errors go to job logs, notifications and lego's own log.
type quietDNS struct {
	challenge.Provider
	hide *strings.Replacer
}

func (p quietDNS) quiet(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(p.hide.Replace(err.Error()))
}

func (p quietDNS) Present(domain, token, keyAuth string) error {
	return p.quiet(p.Provider.Present(domain, token, keyAuth))
}

func (p quietDNS) CleanUp(domain, token, keyAuth string) error {
	return p.quiet(p.Provider.CleanUp(domain, token, keyAuth))
}

// Timeout is what lego takes when a provider does not say it.
func (p quietDNS) Timeout() (timeout, interval time.Duration) {
	if t, ok := p.Provider.(challenge.ProviderTimeout); ok {
		return t.Timeout()
	}
	return dns01.DefaultPropagationTimeout, dns01.DefaultPollingInterval
}

// sequentialDNS is a provider that can prove only one name at a time. lego looks for this method.
type sequentialDNS interface{ Sequential() time.Duration }

type quietSequentialDNS struct {
	quietDNS
	sequentialDNS
}
