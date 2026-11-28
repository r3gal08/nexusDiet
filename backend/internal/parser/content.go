package parser

// ArticleResult holds the structured data extracted from a webpage or media item.
// Extraction is performed client-side by the browser extension.
type ArticleResult struct {
	VisitKey      string // Client-generated per-session key for dwell upserts
	Title         string // Clean headline or video/post title
	Byline        string // Author/creator credit
	ContentSnippet string // Short display excerpt
	ContentClean  string // Full readable body text
	WordCount     int    // Computed from ContentClean
	SiteName      string // Source site name
	PublishedTime string // ISO-8601 publication date if available
	Timestamp     string // ISO-8601 UTC capture time

	// Enriched diet metadata
	Platform       string // Web | YouTube | Reddit | X | Instagram
	Medium         string // article | video | forum | feed
	Source         string // Publisher, subreddit, channel, or @handle
	PrimarySubject string // Canonical 3-6 word topic/story
	Tone           string // positive | neutral | negative
	Lean           string // left | center | right | n/a
	DwellSeconds   int    // Active foreground viewing time
	ScrollDepth    int    // Max scroll percentage (0-100)
}
