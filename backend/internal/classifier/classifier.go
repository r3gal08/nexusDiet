package classifier

import (
	"regexp"
	"strings"
)

// AllowedCategories lists the canonical lowercase categories shared between backend and dashboard.
var AllowedCategories = map[string]bool{
	"tech":          true,
	"news":          true,
	"finance":       true,
	"climate":       true,
	"science":       true,
	"lifestyle":     true,
	"entertainment": true,
	"sports":        true,
	"history":       true,
	"uncategorized": true,
}

// AllowedTones lists canonical emotional tone labels.
var AllowedTones = map[string]bool{
	"positive": true,
	"neutral":  true,
	"negative": true,
}

// AllowedLeans lists canonical ideological lean labels.
var AllowedLeans = map[string]bool{
	"left":   true,
	"center": true,
	"right":  true,
	"n/a":    true,
}

// CategoryDictionary contains fallback keywords for instant zero-latency categorization
// before the async Ollama classifier finishes (or when Ollama is offline).
var CategoryDictionary = map[string][]string{
	"tech":          {"software", "programming", "hardware", "app", "developer", "cloud", "ai", "llm", "cybersecurity", "tech", "algorithm", "javascript", "python", "golang", "kubernetes", "linux", "server", "database", "postgres", "docker", "computer"},
	"news":          {"election", "government", "congress", "senate", "lawmaker", "policy", "president", "vote", "campaign", "parliament", "breaking", "treaty", "court", "ruling", "diplomatic", "privacy", "breach", "legislation"},
	"finance":       {"economy", "inflation", "recession", "mortgage", "interest", "market", "stock", "earnings", "fed", "bank", "layoff", "housing", "debt", "investment", "revenue", "gdp", "tariff"},
	"climate":       {"climate", "wildfire", "drought", "emissions", "carbon", "flooding", "heatwave", "renewable", "solar", "glacier", "warming", "tipping", "biodiversity", "energy"},
	"science":       {"research", "study", "scientist", "physics", "biology", "space", "astronomy", "dna", "chemistry", "quantum", "experiment", "molecule", "neuroscience", "genome"},
	"lifestyle":     {"sleep", "fitness", "workout", "recipe", "cooking", "health", "nutrition", "garden", "mobility", "training", "travel", "productivity", "meditation", "habit"},
	"entertainment": {"movie", "film", "celebrity", "music", "album", "actor", "hollywood", "concert", "singer", "tv", "show", "director", "comedy", "documentary", "game", "gaming"},
	"sports":        {"football", "basketball", "soccer", "olympics", "tournament", "championship", "coach", "athlete", "nfl", "nba", "pitch", "goal", "stadium"},
	"history":       {"century", "ancient", "war", "historical", "empire", "archaeology", "museum", "medieval", "chronicle", "artifact", "dynasty"},
}

var negativeToneWords = []string{
	"collapse", "crisis", "fear", "fears", "warn", "warning", "casualties", "strike", "strikes",
	"attack", "outrage", "disaster", "layoff", "layoffs", "breach", "worst", "threat", "doom",
	"disinformation", "instability", "panic", "crash", "failure", "displaces", "escalat",
}

var positiveToneWords = []string{
	"breakthrough", "success", "wins", "award", "reopens", "volunteer", "solution", "progress",
	"improve", "improvement", "guide", "tips", "cozy", "record", "clean", "healthy", "helpful",
	"tutorial", "celebrate", "joy", "benefit",
}

// precompile regexes for performance
var regexMap map[string][]*regexp.Regexp

func init() {
	regexMap = make(map[string][]*regexp.Regexp)
	for category, words := range CategoryDictionary {
		for _, word := range words {
			re := regexp.MustCompile(`\b` + word + `\b`)
			regexMap[category] = append(regexMap[category], re)
		}
	}
}

// NormalizeCategory maps legacy or free-form category names into canonical lowercase values.
func NormalizeCategory(cat string) string {
	c := strings.ToLower(strings.TrimSpace(cat))
	switch c {
	case "technology":
		return "tech"
	case "politics":
		return "news"
	case "business", "economics":
		return "finance"
	case "environment":
		return "climate"
	case "health", "wellness", "food":
		return "lifestyle"
	}
	if AllowedCategories[c] {
		return c
	}
	return "uncategorized"
}

// NormalizeTone coerces a tone string to positive | neutral | negative.
func NormalizeTone(tone string) string {
	t := strings.ToLower(strings.TrimSpace(tone))
	if AllowedTones[t] {
		return t
	}
	return "neutral"
}

// NormalizeLean coerces a lean string to left | center | right | n/a.
func NormalizeLean(lean string) string {
	l := strings.ToLower(strings.TrimSpace(lean))
	switch l {
	case "left", "center-left", "lean-left":
		return "left"
	case "right", "center-right", "lean-right":
		return "right"
	case "center", "centrist", "moderate", "balanced":
		return "center"
	default:
		return "n/a"
	}
}

// Categorize calculates a category based on keyword matching heuristics.
func Categorize(title, keywords, description, content string) string {
	title = strings.ToLower(title)
	keywords = strings.ToLower(keywords)
	description = strings.ToLower(description)
	content = strings.ToLower(content)

	scores := make(map[string]int, len(CategoryDictionary))
	for category, regexList := range regexMap {
		for _, re := range regexList {
			if re.MatchString(title) {
				scores[category] += 3
			}
			if matches := re.FindAllString(keywords, -1); matches != nil {
				scores[category] += len(matches) * 3
			}
			if matches := re.FindAllString(description, -1); matches != nil {
				scores[category] += len(matches) * 2
			}
			if matches := re.FindAllString(content, -1); matches != nil {
				scores[category] += len(matches)
			}
		}
	}

	topCategory := "uncategorized"
	maxScore := 0
	for cat, score := range scores {
		if score > maxScore {
			maxScore = score
			topCategory = cat
		}
	}

	if maxScore < 2 {
		return "uncategorized"
	}
	return topCategory
}

// EstimateTone provides a fast lexical tone heuristic while waiting for Ollama.
func EstimateTone(title, snippet string) string {
	text := strings.ToLower(title + " " + snippet)
	neg, pos := 0, 0
	for _, w := range negativeToneWords {
		if strings.Contains(text, w) {
			neg++
		}
	}
	for _, w := range positiveToneWords {
		if strings.Contains(text, w) {
			pos++
		}
	}
	if neg >= 2 && neg > pos {
		return "negative"
	}
	if pos >= 2 && pos > neg {
		return "positive"
	}
	return "neutral"
}

// FallbackSubject builds a concise primary_subject from title when LLM output isn't available yet.
func FallbackSubject(title string) string {
	s := strings.TrimSpace(title)
	if s == "" {
		return "Untitled item"
	}
	// Strip common publisher suffixes like " - The New York Times" or " | YouTube"
	for _, sep := range []string{" | ", " - ", " — ", " :: "} {
		if idx := strings.Index(s, sep); idx > 15 {
			s = strings.TrimSpace(s[:idx])
			break
		}
	}
	if len(s) > 72 {
		s = strings.TrimSpace(s[:69]) + "..."
	}
	return s
}
