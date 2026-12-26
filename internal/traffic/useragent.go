package traffic

import (
	"regexp"
	"strings"
)

// The User-Agent is read here and thrown away: the full text helps to
// tell one person from another, and no screen shows it.

type agent struct {
	Browser, OS, Device string
}

type agentRule struct {
	token, name string
}

// browsers are in order: Edge and Opera also say Chrome, and Chrome also
// says Safari.
var browsers = []agentRule{
	{"Edg", "Edge"},
	{"OPR/", "Opera"},
	{"SamsungBrowser/", "Samsung Internet"},
	{"Firefox/", "Firefox"},
	{"FxiOS/", "Firefox"},
	{"CriOS/", "Chrome"},
	{"Chrome/", "Chrome"},
	{"Safari/", "Safari"},
	{"AppleWebKit/", "Webview"},
}

// systems are in order: Android also says Linux, and an iPhone says that
// it is like Mac OS X.
var systems = []agentRule{
	{"iPhone", "iOS"},
	{"iPad", "iOS"},
	{"Android", "Android"},
	{"Windows", "Windows"},
	{"CrOS", "ChromeOS"},
	{"Mac OS X", "macOS"},
	{"Linux", "Linux"},
}

// botName finds the name of a robot that says so.
var botName = regexp.MustCompile(`(?i)([a-z0-9._-]*(?:bot|crawler|spider|slurp|monitor|scan)[a-z0-9_-]*)`)

// tools are programs, not people.
var tools = []agentRule{
	{"curl/", "curl"},
	{"wget/", "Wget"},
	{"python", "Python"},
	{"go-http-client", "Go"},
	{"okhttp", "OkHttp"},
	{"axios/", "axios"},
	{"node", "Node.js"},
	{"ruby", "Ruby"},
	{"faraday", "Ruby"},
	{"java/", "Java"},
	{"postman", "Postman"},
	{"sqlmap", "sqlmap"},
	{"nikto", "Nikto"},
	{"nmap", "Nmap"},
	{"zgrab", "zgrab"},
	{"nuclei", "Nuclei"},
	{"headlesschrome", "Headless Chrome"},
	{"facebookexternalhit", "Facebook"},
	{"whatsapp", "WhatsApp"},
}

func parseAgent(raw string) agent {
	if raw == "" {
		return agent{Device: "other"}
	}

	lower := strings.ToLower(raw)

	if name := firstMatch(tools, lower); name != "" {
		return agent{Browser: name, Device: "bot"}
	}

	if name := botName.FindString(raw); name != "" {
		return agent{Browser: shorten(name, 40), Device: "bot"}
	}

	found := agent{
		Browser: firstMatch(browsers, raw),
		OS:      firstMatch(systems, raw),
	}
	found.Device = deviceOf(raw, found)

	return found
}

func firstMatch(rules []agentRule, text string) string {
	for _, rule := range rules {
		if strings.Contains(text, rule.token) {
			return rule.name
		}
	}

	return ""
}

func deviceOf(raw string, found agent) string {
	switch {
	case strings.Contains(raw, "iPad"), found.OS == "Android" && !strings.Contains(raw, "Mobile"):
		return "tablet"
	case found.OS == "iOS", found.OS == "Android":
		return "mobile"
	case found.OS != "":
		return "desktop"
	default:
		return "other"
	}
}

func shorten(text string, limit int) string {
	if len(text) <= limit {
		return text
	}

	return text[:limit]
}
