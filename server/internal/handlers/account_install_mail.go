package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"

	"github.com/ovh-buy/server/internal/app"
	"github.com/ovh-buy/server/internal/ovh"
)

// Classification does not depend on a password link (e.g. SSH key installs).
type installMail struct {
	Kind     string `json:"kind"`
	Host     string `json:"host,omitempty"`
	IPv4     string `json:"ipv4,omitempty"`
	IPv6     string `json:"ipv6,omitempty"`
	OS       string `json:"os,omitempty"`
	User     string `json:"user,omitempty"`
	SSHPort  uint16 `json:"sshPort,omitempty"`
	RDPPort  uint16 `json:"rdpPort,omitempty"`
	RDP      bool   `json:"rdp,omitempty"`
	Region   string `json:"region,omitempty"`
	secretID string // Never add the token to the metadata.
}

var (
	installSubject = regexp.MustCompile(`(?i)^\s*(?:\[[^\]\r\n]+\]\s*)*(install of your VPS|installation of your dedicated server)\b`)
	installHost    = regexp.MustCompile(`(?i)\[([a-z0-9-]+(?:\.[a-z0-9-]+)+)\]`)
	installField   = regexp.MustCompile(`(?im)^[ \t*-]*(server name|hostname|vps name|operating system|os|distribution|username|user name|user|login|ssh port|ssh listening port|rdp port|rdp listening port|remote desktop port|ip(?:v[46])?(?: address)?)[ \t]*:[ \t]*([^\r\n]+)`)
	// Avoid treating SSH instructions for a Windows client as a Windows server.
	installRDP = regexp.MustCompile(`(?i)\b(?:(?:via|through|using|with)\s+(?:the\s+)?(?:rdp|remote desktop)|windows server\s+20[0-9]{2}|windows (?:vps|user)|remote desktop protocol)\b`)
	// Only the documented password fields and exact console URL shapes are accepted.
	installLink = regexp.MustCompile(`(?im)^[ \t*-]*(?:please generate your password using|password)\s*:\s*<?https://console\.(eu|us|ca)\.ovhcloud\.com/account/#/secret/\?id=([a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12})>?(?:[ \t\r]|$)`)
)

func parseInstallMail(subject, body string) *installMail {
	match := installSubject.FindStringSubmatch(subject)
	if match == nil {
		return nil
	}
	info := &installMail{Kind: "dedicated"}
	if strings.EqualFold(match[1], "Install of your VPS") {
		info.Kind = "vps"
	}
	if host := installHost.FindStringSubmatch(subject); host != nil {
		info.Host = host[1]
	}
	for _, field := range installField.FindAllStringSubmatch(body, -1) {
		value := strings.TrimSpace(field[2])
		switch strings.ToLower(field[1]) {
		case "server name", "hostname", "vps name":
			if info.Host == "" {
				info.Host = value
			}
		case "operating system", "os", "distribution":
			info.OS = value
		case "username", "user name", "user", "login":
			info.User = value
		case "ssh port", "ssh listening port", "rdp port", "rdp listening port", "remote desktop port":
			if port, err := strconv.ParseUint(value, 10, 16); err == nil && port > 0 {
				if strings.HasPrefix(strings.ToLower(field[1]), "ssh") {
					info.SSHPort = uint16(port)
				} else {
					info.RDPPort = uint16(port)
				}
			}
		default:
			address, _, _ := strings.Cut(value, "/")
			if ip, err := netip.ParseAddr(address); err == nil {
				if ip.Is4() {
					info.IPv4 = ip.String()
				} else {
					info.IPv6 = ip.String()
				}
			}
		}
	}
	info.RDP = info.RDPPort != 0 || strings.Contains(strings.ToLower(info.OS), "windows") ||
		(info.OS == "" && info.SSHPort == 0 && (strings.EqualFold(info.User, "Administrator") || installRDP.MatchString(body)))
	if links := installLink.FindAllStringSubmatch(body, 2); len(links) == 1 {
		info.Region = strings.ToUpper(links[0][1])
		// CA has no published /secret API. Keep it display-only, without a retrieval token.
		if info.Region != "CA" {
			info.secretID = links[0][2]
		}
	}
	return info
}

type installPassword struct {
	Secret     string    `json:"secret"`
	Expiration time.Time `json:"expiration"`
}

// Reuse the account's transport, not its signed SDK request or an email-supplied URL.
func fetchInstallPassword(ctx context.Context, transport http.RoundTripper, info *installMail) (installPassword, int) {
	// The mailbox and secret can be hosted in different regions. Only use the
	// region of the verified link, never forward its ID to a fallback region.
	var endpoint string
	switch info.Region {
	case "EU":
		endpoint = "https://api.eu.ovhcloud.com/1.0/secret/retrieve"
	case "US":
		endpoint = "https://api.us.ovhcloud.com/1.0/secret/retrieve"
	default:
		return installPassword{}, http.StatusConflict
	}
	payload, _ := json.Marshal(map[string]string{"id": info.secretID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return installPassword{}, http.StatusBadGateway
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return installPassword{}, http.StatusBadGateway
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusGone:
		return installPassword{}, http.StatusGone
	case http.StatusOK:
		var result installPassword
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&result); err != nil || result.Secret == "" || result.Expiration.IsZero() {
			return installPassword{}, http.StatusBadGateway
		}
		if !result.Expiration.After(time.Now()) {
			return installPassword{}, http.StatusGone
		}
		return result, http.StatusOK
	default:
		return installPassword{}, http.StatusBadGateway
	}
}

func RetrieveInstallPassword(state *app.State) gin.HandlerFunc {
	// Coalesce overlapping requests only. Never persist or retry a secret response.
	var pending singleflight.Group
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		account, ok := ovhAccountFor(state, c)
		if err != nil || id <= 0 || !ok || account.ID == "" || c.Query("account") != account.ID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid account or email"})
			return
		}
		client, err := ovhClientFor(state, c)
		if err != nil {
			noOVHRespAccount(c)
			return
		}
		// Re-read through the selected account. The browser cannot choose a token or URL.
		var mail struct {
			ID            int64
			Subject, Body string
		}
		ctx := c.Request.Context()
		if err := client.GetWithContext(ctx, "/me/notification/email/history/"+strconv.FormatInt(id, 10), &mail); err != nil || mail.ID != id {
			c.JSON(http.StatusBadGateway, gin.H{"error": "Email unavailable", "code": "INSTALL_EMAIL_UNAVAILABLE"})
			return
		}
		info := parseInstallMail(mail.Subject, mail.Body)
		current, exists := state.FindAccount(account.ID)
		if !exists || !ovh.SameClientConfiguration(account, current) || info == nil || info.secretID == "" {
			c.JSON(http.StatusConflict, gin.H{"error": "Invalid installation email or account"})
			return
		}
		type outcome struct {
			password installPassword
			status   int
		}
		value, _, _ := pending.Do(account.ID+":"+info.Region+":"+info.secretID, func() (any, error) {
			password, status := fetchInstallPassword(ctx, client.Client.Transport, info)
			return outcome{password, status}, nil
		})
		result := value.(outcome)
		if result.status != http.StatusOK {
			c.JSON(result.status, gin.H{"error": "Password unavailable", "code": "INSTALL_SECRET_UNAVAILABLE"})
			return
		}
		c.JSON(http.StatusOK, result.password)
	}
}
