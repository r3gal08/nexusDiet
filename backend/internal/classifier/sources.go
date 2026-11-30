package classifier

import (
	"net/url"
	"strings"
)

// SourceMetadata holds inferred platform, medium, clean source label, and optional known ideological lean.
type SourceMetadata struct {
	Platform string
	Medium   string
	Source   string
	Lean     string // left | center | right | n/a
}

// knownDomainLean maps well-known news/opinion hostnames to broad media-bias buckets.
// Used as a grounding anchor so local LLMs don't hallucinate bias on known publications
// or misclassify neutral technical docs.
var knownDomainLean = map[string]string{
	// Center / wire services
	"reuters.com":        "center",
	"apnews.com":         "center",
	"bbc.com":            "center",
	"bbc.co.uk":          "center",
	"npr.org":            "center",
	"pbs.org":            "center",
	"economist.com":      "center",
	"ft.com":             "center",
	"bloomberg.com":      "center",
	"wsj.com":            "center",
	"axios.com":          "center",
	"thehill.com":        "center",
	"csmonitor.com":      "center",
	"politico.com":       "center",
	"propublica.org":     "center",
	"forbes.com":         "center",
	"cnbc.com":           "center",
	"marketwatch.com":    "center",
	"usatoday.com":       "center",
	// Left-leaning mainstream / opinion
	"nytimes.com":        "left",
	"washingtonpost.com": "left",
	"theguardian.com":    "left",
	"theatlantic.com":    "left",
	"vox.com":            "left",
	"slate.com":          "left",
	"msnbc.com":          "left",
	"cnn.com":            "left",
	"huffpost.com":       "left",
	"motherjones.com":    "left",
	"newyorker.com":      "left",
	"jacobin.com":        "left",
	"thedailybeast.com":  "left",
	"theintercept.com":   "left",
	"democracynow.org":   "left",
	// Right-leaning mainstream / opinion
	"foxnews.com":        "right",
	"nypost.com":         "right",
	"nationalreview.com": "right",
	"dailywire.com":      "right",
	"breitbart.com":      "right",
	"washingtontimes.com": "right",
	"washingtonexaminer.com": "right",
	"thefederalist.com":  "right",
	"spectator.org":      "right",
	"reason.com":         "right",
	"theblaze.com":       "right",
	"newsmax.com":        "right",
	"dailymail.co.uk":    "right",
	"telegraph.co.uk":    "right",
}

// InferSourceMetadata derives platform, medium, display source, and known lean from URL and client hints.
func InferSourceMetadata(rawURL, clientPlatform, clientMedium, clientSource, siteName string) SourceMetadata {
	meta := SourceMetadata{
		Platform: "Web",
		Medium:   "article",
		Source:   strings.TrimSpace(clientSource),
		Lean:     "n/a",
	}

	parsed, err := url.Parse(rawURL)
	host := ""
	path := ""
	if err == nil && parsed != nil {
		host = strings.ToLower(strings.TrimPrefix(parsed.Hostname(), "www."))
		path = parsed.Path
	}

	switch {
	case host == "youtube.com" || host == "m.youtube.com" || host == "youtu.be":
		meta.Platform = "YouTube"
		if path == "/" || strings.HasPrefix(path, "/feed") || strings.HasPrefix(path, "/results") {
			meta.Medium = "feed"
		} else {
			meta.Medium = "video"
		}
	case host == "reddit.com" || host == "old.reddit.com" || strings.HasSuffix(host, ".reddit.com"):
		meta.Platform = "Reddit"
		if strings.Contains(path, "/comments/") {
			meta.Medium = "forum"
		} else {
			meta.Medium = "feed"
		}
		if meta.Source == "" {
			if sub := extractSubreddit(path); sub != "" {
				meta.Source = sub
			}
		}
	case host == "facebook.com" || host == "m.facebook.com" || host == "web.facebook.com" || host == "fb.com":
		meta.Platform = "Facebook"
		if strings.HasPrefix(path, "/watch") || strings.HasPrefix(path, "/reel") || strings.Contains(path, "/videos/") {
			meta.Medium = "video"
		} else {
			meta.Medium = "feed"
		}
	case host == "x.com" || host == "twitter.com" || host == "mobile.twitter.com":
		meta.Platform = "X"
		meta.Medium = "feed"
	case host == "instagram.com":
		meta.Platform = "Instagram"
		meta.Medium = "feed"
	case host == "news.ycombinator.com":
		meta.Platform = "Web"
		if strings.HasPrefix(path, "/item") {
			meta.Medium = "forum"
		} else {
			meta.Medium = "feed"
		}
		if meta.Source == "" {
			meta.Source = "Hacker News"
		}
	case host == "lobste.rs":
		meta.Platform = "Web"
		if strings.HasPrefix(path, "/s/") {
			meta.Medium = "forum"
		} else {
			meta.Medium = "feed"
		}
		if meta.Source == "" {
			meta.Source = "Lobsters"
		}
	case host == "bsky.app":
		meta.Platform = "Bluesky"
		meta.Medium = "feed"
	case host == "tiktok.com":
		meta.Platform = "TikTok"
		meta.Medium = "video"
	}

	// Respect explicit client platform/medium hints when provided
	if p := strings.TrimSpace(clientPlatform); p != "" && meta.Platform == "Web" {
		meta.Platform = p
	}
	if m := strings.TrimSpace(clientMedium); m != "" {
		meta.Medium = strings.ToLower(m)
	}

	if meta.Source == "" {
		if strings.TrimSpace(siteName) != "" {
			meta.Source = strings.TrimSpace(siteName)
		} else if host != "" {
			meta.Source = host
		} else {
			meta.Source = meta.Platform
		}
	}

	if lean, ok := LookupDomainLean(host); ok {
		meta.Lean = lean
	}

	return meta
}

// LookupDomainLean checks the hostname (and parent domain) against knownDomainLean.
func LookupDomainLean(host string) (string, bool) {
	host = strings.ToLower(strings.TrimPrefix(host, "www."))
	if lean, ok := knownDomainLean[host]; ok {
		return lean, true
	}
	parts := strings.Split(host, ".")
	if len(parts) > 2 {
		parent := strings.Join(parts[len(parts)-2:], ".")
		if lean, ok := knownDomainLean[parent]; ok {
			return lean, true
		}
	}
	return "n/a", false
}

func extractSubreddit(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 2 && strings.EqualFold(parts[0], "r") && parts[1] != "" {
		return "r/" + parts[1]
	}
	return ""
}
