package parser

// ArticleResult holds structured content, engagement, and multimodal hints extracted from a page or feed card.
type ArticleResult struct {
	VisitKey       string // Client-generated per-item/card key for dwell upserts
	Title          string // Clean headline, post title, or video title
	Byline         string // Author/creator credit
	ContentSnippet string // Short display excerpt
	ContentClean   string // Readable body text
	DiscussionText string // Top visible comments (Reddit/YouTube) for separate comment-tone scoring
	ImageBase64    string // Optional cached image bytes (base64, no data: prefix) for vision classification
	ImageURL       string // Optional image URL fallback for memes/infographics
	WordCount      int    // Computed from ContentClean
	SiteName       string // Source site name
	PublishedTime  string // ISO-8601 publication date if available
	Timestamp      string // ISO-8601 UTC capture time

	// Diet & engagement dimensions
	Platform       string // Web | YouTube | Reddit | Facebook | X | Instagram
	Medium         string // article | video | forum | feed
	Depth          string // skim | deep
	Source         string // Publisher, r/subreddit, FB Group/Author, channel, or @handle
	PrimarySubject string // Canonical 3-6 word topic/story
	Tone           string // positive | neutral | negative
	DiscussionTone string // positive | neutral | negative | toxic | n/a
	ContentQuality string // deep_analysis | reporting | tutorial | discussion | opinion | entertainment | meme | clickbait | rage_bait
	Lean           string // left | center | right | n/a
	NutritionScore int    // 1-10
	DwellSeconds   int    // Active foreground viewing time
	ScrollDepth    int    // Max scroll percentage (0-100)
}
