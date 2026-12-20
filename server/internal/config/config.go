package config

import (
	"net"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	ListenAddr       string
	DataDir          string
	RecordingsDir    string
	OwnerPassword    string
	MediaMTXRTSPHost string
	MediaMTXRTSPPort string
	MediaMTXWHEPURL  string
	DetectorSecret   string
	TelegramBotToken string
	TelegramChatID   string
	RetentionDays    int
	AllowedOrigins   []string
	CookieSecure     bool
}

func Load() Config {
	listen := envOr("VEREDACAM_ADDR", ":8080")
	dataDir := envOr("VEREDACAM_DATA_DIR", "../data")
	recordingsDir := envOr("VEREDACAM_RECORDINGS_DIR", defaultRecordingsDir())
	ownerPass := envOr("VEREDACAM_OWNER_PASSWORD", "veredacam1234")
	rtspHost := envOr("VEREDACAM_MEDIAMTX_RTSP_HOST", detectPrimaryLANIP())
	rtspPort := envOr("VEREDACAM_MEDIAMTX_RTSP_PORT", "8554")
	whepURL := strings.TrimRight(envOr("VEREDACAM_MEDIAMTX_WHEP_URL", "http://127.0.0.1:8889"), "/")
	detectorSecret := envOr("VEREDACAM_DETECTOR_SECRET", "dev-local-detector-secret")
	tgToken := strings.TrimSpace(os.Getenv("VEREDACAM_TELEGRAM_BOT_TOKEN"))
	tgChat := strings.TrimSpace(os.Getenv("VEREDACAM_TELEGRAM_CHAT_ID"))
	cookieSecure := strings.EqualFold(os.Getenv("VEREDACAM_COOKIE_SECURE"), "true")

	rawOrigins := envOr("VEREDACAM_ALLOWED_ORIGINS", "")
	originSet := map[string]struct{}{
		"http://127.0.0.1:8080":   {},
		"http://localhost:8080":   {},
		"http://" + rtspHost + ":8080": {},
	}
	for _, ip := range allLocalIPv4s() {
		originSet["http://"+ip+":8080"] = struct{}{}
	}
	for _, o := range strings.Split(rawOrigins, ",") {
		o = strings.TrimSpace(o)
		if o != "" {
			originSet[o] = struct{}{}
		}
	}
	origins := make([]string, 0, len(originSet))
	for o := range originSet {
		origins = append(origins, o)
	}

	return Config{
		ListenAddr:       listen,
		DataDir:          dataDir,
		RecordingsDir:    recordingsDir,
		OwnerPassword:    ownerPass,
		MediaMTXRTSPHost: rtspHost,
		MediaMTXRTSPPort: rtspPort,
		MediaMTXWHEPURL:  whepURL,
		DetectorSecret:   detectorSecret,
		TelegramBotToken: tgToken,
		TelegramChatID:   tgChat,
		RetentionDays:    30,
		AllowedOrigins:   origins,
		CookieSecure:     cookieSecure,
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func defaultRecordingsDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Desktop", "grabaciones_camara_v1")
	}
	return "../data/recordings"
}

// detectPrimaryLANIP picks the real home LAN IPv4 (skipping VPN/VMware/Docker/WSL adapters).
func detectPrimaryLANIP() string {
	ifaces, err := net.Interfaces()
	if err == nil {
		var best192, best10, best172 string
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
				continue
			}
			lname := strings.ToLower(iface.Name)
			if isVirtualOrVPNName(lname) {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok || ipNet.IP == nil {
					continue
				}
				v4 := ipNet.IP.To4()
				if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
					continue
				}
				s := v4.String()
				switch {
				case v4[0] == 192 && v4[1] == 168 && best192 == "":
					best192 = s
				case v4[0] == 10 && best10 == "":
					best10 = s
				case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31 && best172 == "":
					best172 = s
				}
			}
		}
		if best192 != "" {
			return best192
		}
		if best10 != "" {
			return best10
		}
		if best172 != "" {
			return best172
		}
	}
	return "127.0.0.1"
}

func isVirtualOrVPNName(lowerName string) bool {
	bad := []string{
		"vmware", "vmnet", "virtual", "vbox", "vethernet", "wsl", "docker",
		"hyper-v", "wireguard", "warp", "cloudflare", "tailscale", "zerotier",
		"nordlynx", "openvpn", "tun", "tap", "wg", "hamachi", "loopback",
	}
	for _, b := range bad {
		if strings.Contains(lowerName, b) {
			return true
		}
	}
	return false
}

func allLocalIPv4s() []string {
	var out []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP != nil && !ipNet.IP.IsLoopback() {
			if v4 := ipNet.IP.To4(); v4 != nil && !v4.IsLinkLocalUnicast() {
				out = append(out, v4.String())
			}
		}
	}
	return out
}
