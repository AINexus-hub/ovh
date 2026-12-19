package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ovh-buy/server/internal/types"
)

const testInstallID = "00000000-0000-4000-8000-000000000001"
const testInstallLink = "https://console.eu.ovhcloud.com/account/#/secret/?id=" + testInstallID
const testInstallSubject = "[user@example.org] [ns1.example.org] Installation of your dedicated server"

func TestInstallMailClassification(t *testing.T) {
	body := "- IPv4 address: 192.0.2.10\r\n- IPv6: 2001:db8::1/64\r\n- OS: Ubuntu 24.04\r\n- login: ubuntu\r\n- password: " + testInstallLink + "\r\n"
	info := parseInstallMail(testInstallSubject, body)
	if info == nil || info.Kind != "dedicated" || info.Host != "ns1.example.org" || info.IPv4 != "192.0.2.10" || info.IPv6 != "2001:db8::1" || info.User != "ubuntu" || info.OS != "Ubuntu 24.04" || info.Region != "EU" || info.secretID != testInstallID {
		t.Fatal("dedicated server details not parsed")
	}
	data, _ := json.Marshal(info)
	if strings.Contains(string(data), testInstallID) {
		t.Fatal("metadata included the secret ID")
	}
	vps := parseInstallMail("[vps-1.vps.ovh.us] Install of your VPS [user@example.org]", "Please generate your password using:\n"+strings.Replace(testInstallLink, ".eu.", ".us.", 1))
	if vps == nil || vps.Kind != "vps" || vps.Host != "vps-1.vps.ovh.us" || vps.Region != "US" {
		t.Fatal("VPS not parsed")
	}
	for _, subject := range []string{"[vps-1.vps.ovh.us] Automated backup activated on your VPS", "Your ns1 dedicated server is available!", "[Invoice 12]", "Re: Install of your VPS"} {
		if parseInstallMail(subject, body) != nil {
			t.Errorf("unexpected installation: %s", subject)
		}
	}
	for _, value := range []string{"", "http://console.eu.ovhcloud.com/account/#/secret/?id=" + testInstallID, strings.Replace(testInstallLink, ".com/", ".com.evil.test/", 1), testInstallLink + "&other=1", testInstallLink + "\npassword: " + testInstallLink, testInstallLink + "0"} {
		if info := parseInstallMail("Install of your VPS", "password: "+value); info == nil || info.Region != "" || info.secretID != "" {
			t.Fatal("missing or unsafe link should classify without retrieval")
		}
	}
}

func TestInstallMailSSHPort(t *testing.T) {
	for body, want := range map[string]uint16{
		"- SSH port: 2222\r\n":     2222,
		"ssh listening port: 22":   22,
		"SSH Port: 65535":          65535,
		"SSH port: 65536":          0,
		"SSH port: 0":              0,
		"SSH port: 22 -o invalid":  0,
		"RDP port: 3389\nPort: 80": 0,
	} {
		if got := parseInstallMail(testInstallSubject, body).SSHPort; got != want {
			t.Errorf("%q: got %d, want %d", body, got, want)
		}
	}
}

func TestInstallMailRDP(t *testing.T) {
	for _, tc := range []struct {
		body string
		rdp  bool
		port uint16
	}{
		{"OS: Windows Server 2022\r\n- user: custom", true, 0},
		{"- user: Administrator", true, 0},
		{"- username: Windows user", true, 0},
		{"You can connect via Remote Desktop (RDP).", true, 0},
		{"- RDP port: 3390\nSSH port: 2202", true, 3390},
		{"Remote Desktop port: 3389", true, 3389},
		{"OS: Windows Server\nRDP port: 65536", true, 0},
		{"From a Windows client, connect via SSH.\n- login: ubuntu", false, 0},
		{"OS: Debian\nuser: administrator", false, 0},
	} {
		info := parseInstallMail(testInstallSubject, tc.body)
		if info.RDP != tc.rdp || info.RDPPort != tc.port {
			t.Errorf("%q: RDP=%v port=%d", tc.body, info.RDP, info.RDPPort)
		}
	}
}

func TestInstallMailRetrieval(t *testing.T) {
	for _, tc := range []struct {
		name, accountRegion, linkRegion, subject string
		upstream, want, calls                    int
	}{
		{"eu", "eu", "eu", testInstallSubject, 200, 200, 1},
		{"us", "us", "us", "Install of your VPS", 200, 200, 1},
		{"us_account_eu_dedicated", "us", "eu", testInstallSubject, 200, 200, 1},
		{"ca_account_eu_link", "ca", "eu", testInstallSubject, 200, 200, 1},
		{"ca_account_us_link", "ca", "us", "Install of your VPS", 200, 200, 1},
		{"ca_link_manual_only", "ca", "ca", testInstallSubject, 200, 409, 0},
		{"unrelated", "eu", "eu", "Invoice", 200, 409, 0},
		{"expired", "eu", "eu", testInstallSubject, 404, 410, 1},
		{"failure", "us", "eu", testInstallSubject, 503, 502, 1},
		{"redirect", "eu", "eu", testInstallSubject, 307, 502, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, _ := newWatchTestMonitor(t)
			st.Accounts = []types.OVHAccount{{ID: "fixture", Endpoint: "ovh-" + tc.accountRegion, AppKey: "test", AppSecret: "test", ConsumerKey: "test", IsDefault: true}}
			client, err := st.OVH.ClientFor("fixture")
			if err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			client.Client.Transport = queuePreorderTransport(func(r *http.Request) (*http.Response, error) {
				status, body, header := 200, "", http.Header{}
				switch {
				case strings.HasSuffix(r.URL.Path, "/auth/time"):
					body = jsonNumber(time.Now().Unix())
				case strings.HasSuffix(r.URL.Path, "/me/notification/email/history"):
					body = `[42]`
				case strings.HasSuffix(r.URL.Path, "/me/notification/email/history/42"):
					if (tc.accountRegion == "us" && r.URL.Host != "api.us.ovhcloud.com") || (tc.accountRegion == "ca" && r.URL.Host != "ca.api.ovh.com") {
						t.Error("email must be read from the selected account's region")
					}
					link := strings.Replace(testInstallLink, ".eu.", "."+tc.linkRegion+".", 1)
					b, _ := json.Marshal(gin.H{"id": 42, "subject": tc.subject, "body": "  - password: " + link + "\r\nThe link will expire 7 days from now."})
					body = string(b)
				case r.URL.String() == "https://api."+tc.linkRegion+".ovhcloud.com/1.0/secret/retrieve":
					calls.Add(1)
					data, _ := io.ReadAll(r.Body)
					if r.Method != "POST" || r.Header.Get("X-Ovh-Signature") != "" || string(data) != `{"id":"`+testInstallID+`"}` {
						t.Error("bad secret request")
					}
					status = tc.upstream
					body = `{"secret":"fixture-only","expiration":"2099-01-01T00:00:00Z","extra":"private"}`
					header.Set("Location", "https://example.invalid/")
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					status = 500
				}
				return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			router := gin.New()
			router.GET("/mail", GetEmailHistory(st))
			router.POST("/mail/:id", RetrieveInstallPassword(st))
			list := payRequest(router, "GET", "/mail?account=fixture", "")
			if list.Code != 200 || list.Header().Get("Cache-Control") != "no-store" || strings.Contains(list.Body.String(), `"installation"`) != (tc.subject != "Invoice") || calls.Load() != 0 {
				t.Fatal("list did not classify passively")
			}
			if tc.linkRegion == "ca" && !strings.Contains(list.Body.String(), `"region":"CA"`) {
				t.Fatal("CA link not recognized for manual retrieval")
			}
			for _, path := range []string{"/mail/42", "/mail/42?account=wrong", "/mail/invalid?account=fixture"} {
				if w := payRequest(router, "POST", path, ""); w.Code != 400 || calls.Load() != 0 {
					t.Fatal("invalid scope or email accepted")
				}
			}
			w := payRequest(router, "POST", "/mail/42?account=fixture", `{"id":"ignore-this"}`)
			if w.Code != tc.want || int(calls.Load()) != tc.calls || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d calls=%d", w.Code, calls.Load())
			}
			if strings.Contains(w.Body.String(), testInstallID) || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "fixture-only") != (tc.want == 200) {
				t.Fatal("bad response redaction")
			}
		})
	}
}
