package classifier

import (
	"regexp"
	"strings"
)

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

var AllowedTones = map[string]bool{
	"positive": true,
	"neutral":  true,
	"negative": true,
}

var AllowedDiscussionTones = map[string]bool{
	"positive": true,
	"neutral":  true,
	"negative": true,
	"toxic":    true,
	"n/a":      true,
}

var AllowedQualities = map[string]bool{
	"deep_analysis": true,
	"reporting":     true,
	"tutorial":      true,
	"discussion":    true,
	"opinion":       true,
	"entertainment": true,
	"meme":          true,
	"clickbait":     true,
	"rage_bait":     true,
}

var AllowedLeans = map[string]bool{
	"left":   true,
	"center": true,
	"right":  true,
	"n/a":    true,
}

var CategoryDictionary = map[string][]string{
	"tech":          {"software", "programming", "hardware", "app", "developer", "cloud", "ai", "llm", "cybersecurity", "tech", "algorithm", "javascript", "python", "golang", "kubernetes", "linux", "server", "database", "postgres", "docker", "computer", "gpu"},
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

// NormalizeCategory maps LLM category output into canonical lowercase values.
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

func NormalizeTone(tone string) string {
	t := strings.ToLower(strings.TrimSpace(tone))
	if AllowedTones[t] {
		return t
	}
	return "neutral"
}

func NormalizeDiscussionTone(tone string) string {
	t := strings.ToLower(strings.TrimSpace(tone))
	if AllowedDiscussionTones[t] {
		return t
	}
	return "n/a"
}

func NormalizeQuality(q string, medium string) string {
	v := strings.ToLower(strings.TrimSpace(q))
	v = strings.ReplaceAll(v, "-", "_")
	v = strings.ReplaceAll(v, " ", "_")
	switch v {
	case "ragebait", "outrage":
		return "rage_bait"
	case "analysis", "longform", "investigative":
		return "deep_analysis"
	case "news", "straight_reporting", "factual":
		return "reporting"
	case "howto", "guide", "documentation":
		return "tutorial"
	}
	if AllowedQualities[v] {
		return v
	}
	if medium == "forum" {
		return "discussion"
	}
	return "reporting"
}

func NormalizeDepth(depth string, dwellSeconds int) string {
	d := strings.ToLower(strings.TrimSpace(depth))
	if d == "skim" && dwellSeconds < 10 {
		return "skim"
	}
	if d == "deep" || dwellSeconds >= 10 {
		return "deep"
	}
	return "skim"
}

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

// ComputeNutritionScore calculates a 1-10 "Information Nutrition Score" combining content quality,
// reading depth, comment-section toxicity, and novelty (penalizing repetitive outrage loops).
func ComputeNutritionScore(quality, depth, tone, discussionTone string, dwellSeconds int, novelty float32) int {
	base := 6
	switch quality {
	case "deep_analysis":
		base = 9
	case "tutorial":
		base = 9
	case "reporting":
		base = 7
	case "discussion":
		base = 6
	case "opinion":
		base = 5
	case "entertainment":
		base = 5
	case "meme":
		base = 3
	case "clickbait":
		base = 2
	case "rage_bait":
		base = 1
	}

	if depth == "deep" && dwellSeconds >= 120 && (quality == "deep_analysis" || quality == "tutorial" || quality == "reporting") {
		base += 1
	}
	if depth == "skim" && base > 6 {
		base -= 1
	}
	if discussionTone == "toxic" {
		base -= 2
	} else if discussionTone == "negative" && tone == "negative" {
		base -= 1
	}
	// Diminishing-returns penalty for re-reading near-duplicate coverage
	if novelty < 0.15 {
		base -= 2
	} else if novelty < 0.30 {
		base -= 1
	}

	if base < 1 {
		return 1
	}
	if base > 10 {
		return 10
	}
	return base
}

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

func FallbackSubject(title string) string {
	s := strings.TrimSpace(title)
	if s == "" {
		return "Untitled item"
	}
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
