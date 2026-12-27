package service

// LintIssue represents a single lint finding.
type LintIssue struct {
	File    string `json:"file"`
	Check   string `json:"check"`
	Level   string `json:"level"` // "FAIL", "WARN", "ERROR", "INFO"
	Message string `json:"message"`
}

// LintReport is the result of running lint checks.
type LintReport struct {
	Issues []LintIssue `json:"issues"`
	Total  int         `json:"total"`
	Errors int         `json:"errors"` // count of FAIL + WARN + ERROR (excludes INFO)
}

// LogEntry represents one line from the log index.
type LogEntry struct {
	Date        string `json:"date"`
	Changes     int    `json:"changes"`
	Hash        string `json:"hash"`
	Title       string `json:"title"`
	ActivityRef string `json:"activity_ref"`
}

// DayLog represents activity entries for a single day.
type DayLog struct {
	Date    string          `json:"date"`
	Entries []ActivityEntry `json:"entries"`
}

// ActivityEntry represents a single activity log entry.
// When AutoLogged is true, Append writes only the H3 header line with no
// description body — used for compact per-file audit entries from PageService.
type ActivityEntry struct {
	Type       string   `json:"type"`
	Title      string   `json:"title"`
	Time       string   `json:"time"`
	Summary    string   `json:"summary,omitempty"`
	Touched    []string `json:"touched,omitempty"`
	AutoLogged bool     `json:"auto_logged,omitempty"`
	// DaySummary, when non-empty, is stored in the day file's frontmatter
	// (summary:) and used verbatim as the meta/log.md index line for the day,
	// overriding the computed digest. Set it once per work session with a
	// whole-day digest; the per-entry Title still describes this one entry.
	DaySummary string `json:"day_summary,omitempty"`
}

// PatchOp represents a single find-and-replace operation.
//
// Replace is a pointer so an omitted "replace" key (nil) is distinguishable
// from an explicit empty string (pointer to ""). An omitted key is rejected by
// Patch; an explicit empty string is a legitimate "delete this text" op.
type PatchOp struct {
	Find    string  `json:"find"`
	Replace *string `json:"replace"`
	// Unique rejects the patch when Find occurs more than once, instead of
	// changing the first match. It protects an edit prepared from an older copy
	// of the page.
	Unique bool `json:"unique,omitempty"`
}

// SearchResponse is the result of a search across one or more engines.
type SearchResponse struct {
	Results   []SearchResult     `json:"results"`
	Engines   []string           `json:"engines"`
	ElapsedMs map[string]float64 `json:"elapsed_ms"`
}

// SearchResult is a single search hit (mirrors search.Result for JSON output).
type SearchResult struct {
	Path    string  `json:"path"`
	Title   string  `json:"title"`
	Score   float64 `json:"score"`
	Snippet string  `json:"snippet"`
	Match   string  `json:"match"`
	Engine  string  `json:"engine"`
}
