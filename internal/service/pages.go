package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jedwards1230/my-wiki/internal/slug"
	"github.com/jedwards1230/my-wiki/internal/vault"
)

// PageInfo describes a wiki page.
type PageInfo struct {
	Path     string `json:"path"`
	Title    string `json:"title,omitempty"`
	HasMeta  bool   `json:"has_meta"`
	Modified string `json:"modified,omitempty"` // RFC 3339, populated when sort_by=modified
}

// PageService provides wiki page CRUD operations.
type PageService struct {
	storage      vault.Storage
	excludedDirs []string
	onMutation   func(MutationEvent)
}

// PageOption configures optional PageService behavior.
type PageOption func(*PageService)

// WithOnMutation sets a callback invoked after successful page mutations.
func WithOnMutation(fn func(MutationEvent)) PageOption {
	return func(s *PageService) { s.onMutation = fn }
}

// WithExcludedDirs sets the directories to exclude from page listing.
// The provided slice is copied so the caller can safely modify it afterward.
func WithExcludedDirs(dirs []string) PageOption {
	cp := make([]string, len(dirs))
	copy(cp, dirs)
	return func(s *PageService) { s.excludedDirs = cp }
}

// NewPageService creates a PageService backed by the given storage.
func NewPageService(storage vault.Storage, opts ...PageOption) *PageService {
	defaults := make([]string, len(vault.DefaultExcludedDirs))
	copy(defaults, vault.DefaultExcludedDirs)
	s := &PageService{
		storage:      storage,
		excludedDirs: defaults,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// ensureMD ensures the path has a .md extension.
func ensureMD(relPath string) string {
	if !strings.HasSuffix(relPath, ".md") {
		relPath += ".md"
	}
	return relPath
}

// ErrPathDenied is returned when a page operation targets a directory that is
// denied to the API/HTTP/MCP page surface (see apiDeniedPrefixes). It is a
// sentinel so the API layer can map it to 404 — refusing to confirm whether
// the underlying file exists.
var ErrPathDenied = errors.New("page not found")

// apiDeniedPrefixes are the vault directories denied for read AND write via
// every page operation reachable over the network (REST API, HTTP markdown
// catch-all, MCP tools).
//
// Scope rationale: the security intent is editor hygiene:
//   - ".obsidian" — Obsidian editor config; exposing/editing it serves no
//     legitimate purpose and risks leaking workspace internals.
//
// "raw" is deliberately NOT denied here: it is a normal indexed folder served by
// the dedicated /raw/ handler (RawHandler), its markdown is a first-class page,
// and its files are valid wikilink targets. Denying it would break legitimate
// raw serving.
var apiDeniedPrefixes = []string{".obsidian"}

// IsAPIDenied reports whether relPath falls under a denied directory
// (apiDeniedPrefixes) and therefore must not be readable or writable through
// the API/HTTP/MCP page surface. The path is cleaned and normalized to
// forward slashes first so that variants like ".obsidian/x", "/.obsidian/x",
// ".obsidian/../.obsidian/x", or back-slashed paths cannot bypass the check.
func IsAPIDenied(relPath string) bool {
	normalized := filepath.ToSlash(filepath.Clean(relPath))
	// Storage joins the path to the vault root, so "/x" and "x" are the same file.
	normalized = strings.TrimLeft(normalized, "/")
	for _, prefix := range apiDeniedPrefixes {
		if normalized == prefix || strings.HasPrefix(normalized, prefix+"/") {
			return true
		}
	}
	return false
}

// Read returns the content of a wiki page at the given relative path.
func (s *PageService) Read(relPath string) (string, error) {
	if IsAPIDenied(relPath) {
		return "", ErrPathDenied
	}
	relPath = ensureMD(relPath)

	data, err := s.storage.ReadFile(relPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Check if the path without .md is a directory
			dirPath := strings.TrimSuffix(relPath, ".md")
			if info, dirErr := s.storage.Stat(dirPath); dirErr == nil && info.IsDir() {
				return "", fmt.Errorf("%s is a directory, not a page", dirPath)
			}
			return "", fmt.Errorf("page not found: %s", relPath)
		}
		return "", err
	}

	return string(data), nil
}

// Write creates or overwrites a wiki page at the given relative path.
// Content is validated for required frontmatter before writing.
func (s *PageService) Write(relPath, content string) error {
	if IsAPIDenied(relPath) {
		return ErrPathDenied
	}
	if err := validateFrontmatter(relPath, content); err != nil {
		return err
	}

	// The server owns the on-disk filename: callers provide intent, not an
	// authoritative path. Slugifying the final segment guarantees a stable,
	// addressable name regardless of how the caller spelled it (smart quotes,
	// double spaces, case). It is idempotent on already-clean paths.
	relPath = slug.NormalizePath(ensureMD(relPath))

	// Check existence before writing to distinguish create vs edit.
	existed := false
	if _, statErr := s.storage.Stat(relPath); statErr == nil {
		existed = true
	} else if !os.IsNotExist(statErr) {
		return statErr
	}

	if err := s.storage.WriteFile(relPath, []byte(content), 0o644); err != nil {
		return err
	}

	if s.onMutation != nil {
		kind := MutationEdit
		if !existed {
			kind = MutationCreate
		}
		s.onMutation(MutationEvent{Kind: kind, Path: filepath.ToSlash(relPath)})
	}

	return nil
}

// ValidationError is returned when page content fails frontmatter validation.
// Callers can type-assert to distinguish validation failures from filesystem errors.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// FindError is returned when a find string of an edit is missing from the page,
// or occurs more than once where it has to be unique.
type FindError struct {
	Message string
}

func (e *FindError) Error() string { return e.Message }

// dateRe matches YYYY-MM-DD format.
var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// validateFrontmatter checks that content has the required frontmatter fields
// for the given path. Wiki pages require title, tags, and date. Files under
// raw/ are plain static hosting and skip page-level validation entirely.
//
// The raw/ check runs against the cleaned, forward-slash form of relPath so
// paths like "raw/../foo.md" (which the storage layer resolves to "foo.md")
// don't bypass wiki-page validation.
func validateFrontmatter(relPath, content string) error {
	normalizedRelPath := filepath.ToSlash(filepath.Clean(relPath))
	if normalizedRelPath == "raw" || strings.HasPrefix(normalizedRelPath, "raw/") {
		return nil
	}

	fm, err := vault.ParseFrontmatterString(content)
	if err != nil {
		return &ValidationError{Message: fmt.Sprintf("failed to parse frontmatter: %v", err)}
	}
	if fm == nil {
		return &ValidationError{Message: "missing frontmatter block (expected --- delimiters)"}
	}

	return validateWikiFrontmatter(fm)
}

func validateWikiFrontmatter(fm map[string]string) error {
	if fm["title"] == "" {
		return &ValidationError{Message: "missing required frontmatter field: title"}
	}
	tags, hasTags := fm["tags"]
	if !hasTags || tags == "" {
		return &ValidationError{Message: "missing required frontmatter field: tags (must have at least one tag)"}
	}
	dateVal, hasDate := fm["date"]
	if !hasDate || dateVal == "" {
		return &ValidationError{Message: "missing required frontmatter field: date"}
	}
	if !dateRe.MatchString(dateVal) {
		return &ValidationError{Message: fmt.Sprintf("invalid date format: expected YYYY-MM-DD, got %q", dateVal)}
	}
	return nil
}

// Delete removes a wiki page at the given relative path.
func (s *PageService) Delete(relPath string) error {
	if IsAPIDenied(relPath) {
		return ErrPathDenied
	}
	relPath = ensureMD(relPath)

	if _, err := s.storage.Stat(relPath); os.IsNotExist(err) {
		return fmt.Errorf("page not found: %s", relPath)
	}

	if err := s.storage.Remove(relPath); err != nil {
		return err
	}

	if s.onMutation != nil {
		s.onMutation(MutationEvent{Kind: MutationDelete, Path: filepath.ToSlash(relPath)})
	}

	return nil
}

// ListOptions configures page listing behavior.
type ListOptions struct {
	Prefix string // filter to pages under this directory
	SortBy string // "name" (default) or "modified"
	Limit  int    // max results (0 = unlimited)
}

// List returns wiki pages under the given options.
func (s *PageService) List(opts ListOptions) ([]PageInfo, error) {
	searchDir := ""
	if opts.Prefix != "" {
		searchDir = opts.Prefix
	}
	sortByMtime := opts.SortBy == "modified"

	type pageWithMtime struct {
		info  PageInfo
		mtime time.Time
	}
	var items []pageWithMtime

	err := s.storage.WalkDir(searchDir, func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			for _, excluded := range s.excludedDirs {
				if rel == excluded {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if filepath.Ext(rel) != ".md" {
			return nil
		}

		// Exclude meta/activity/ and the auto-regenerated meta/log.md index from
		// modified-sorted listings. Both bump mtime on every `wiki-server log`
		// run and would otherwise dominate recents.
		if sortByMtime {
			normRel := filepath.ToSlash(rel)
			if strings.HasPrefix(normRel, "meta/activity/") || normRel == "meta/log.md" {
				return nil
			}
		}

		info := PageInfo{Path: rel}

		// Try to get title from frontmatter (read only a small prefix)
		f, readErr := s.storage.OpenFile(rel, os.O_RDONLY, 0)
		if readErr == nil {
			buf := make([]byte, 1024)
			n, _ := f.Read(buf)
			_ = f.Close()
			if title := extractTitle(buf[:n]); title != "" {
				info.Title = title
				info.HasMeta = true
			}
		}

		// Fallback title from filename when frontmatter title is empty.
		if info.Title == "" {
			info.Title = strings.TrimSuffix(filepath.Base(rel), ".md")
		}

		var mtime time.Time
		if sortByMtime {
			if fi, statErr := s.storage.Stat(rel); statErr == nil {
				mtime = fi.ModTime()
				info.Modified = mtime.UTC().Format(time.RFC3339)
			}
		}

		items = append(items, pageWithMtime{info: info, mtime: mtime})
		return nil
	})
	if err != nil {
		return nil, err
	}

	if sortByMtime {
		sort.Slice(items, func(i, j int) bool {
			return items[i].mtime.After(items[j].mtime)
		})
	}

	if opts.Limit > 0 && len(items) > opts.Limit {
		items = items[:opts.Limit]
	}

	pages := make([]PageInfo, len(items))
	for i, item := range items {
		pages[i] = item.info
	}
	return pages, nil
}

// Move renames/relocates a wiki page from src to dst.
// Both paths have .md ensured. Fails if source does not exist or destination already exists.
func (s *PageService) Move(src, dst string) error {
	if IsAPIDenied(src) || IsAPIDenied(dst) {
		return ErrPathDenied
	}
	src = ensureMD(src)
	// src is matched against an existing file as-is; the destination filename
	// is server-assigned so a move always lands on a stable, addressable slug.
	dst = slug.NormalizePath(ensureMD(dst))

	if _, err := s.storage.Stat(src); os.IsNotExist(err) {
		return fmt.Errorf("source page not found: %s", src)
	} else if err != nil {
		return err
	}

	if _, err := s.storage.Stat(dst); err == nil {
		return fmt.Errorf("destination already exists: %s", dst)
	} else if !os.IsNotExist(err) {
		return err
	}

	if err := s.storage.Rename(src, dst); err != nil {
		return err
	}

	if s.onMutation != nil {
		s.onMutation(MutationEvent{Kind: MutationMove, Path: filepath.ToSlash(dst), From: filepath.ToSlash(src)})
	}

	return nil
}

// PatchResult is a page after Patch changed it.
type PatchResult struct {
	Content string
	// Receipt identifies the edit. Changes needs it to work out what the edit
	// did, and Patch takes it to refuse a page that has changed since.
	Receipt string
}

// Patch applies a series of find-and-replace operations to an existing page.
// If any find string is not found, or a Unique one is found more than once, it
// returns an error without writing. unchangedSince is the receipt of an earlier
// edit, or empty: the page must then be exactly as that edit left it, or Patch
// returns ErrPageChanged without writing.
func (s *PageService) Patch(relPath string, ops []PatchOp, unchangedSince string) (*PatchResult, error) {
	if IsAPIDenied(relPath) {
		return nil, ErrPathDenied
	}
	if len(ops) == 0 {
		return nil, fmt.Errorf("operations must not be empty")
	}
	for i, op := range ops {
		if op.Find == "" {
			return nil, fmt.Errorf("operation %d: find must be non-empty", i)
		}
		if op.Replace == nil {
			return nil, fmt.Errorf("operation %d: replace must be provided", i)
		}
	}

	if unchangedSince != "" {
		// The receipt is for the file the earlier edit saved, which Write named.
		relPath = slug.NormalizePath(ensureMD(relPath))
	}
	content, err := s.Read(relPath)
	if err != nil {
		return nil, err
	}
	rec := receipt{before: digestOf(content)}
	if unchangedSince != "" {
		earlier, err := parseReceipt(unchangedSince)
		if err != nil {
			return nil, err
		}
		if earlier.after != rec.before {
			return nil, ErrPageChanged
		}
	}

	for i, op := range ops {
		at := strings.Index(content, op.Find)
		if at < 0 {
			return nil, &FindError{Message: fmt.Sprintf("patch op %d: find string not found in %s", i, relPath)}
		}
		if n := strings.Count(content, op.Find); op.Unique && n > 1 {
			return nil, &FindError{Message: fmt.Sprintf("patch op %d: find string occurs %d times in %s, want once", i, n, relPath)}
		}
		rec.at = append(rec.at, at)
		content = content[:at] + *op.Replace + content[at+len(op.Find):]
	}
	rec.after = digestOf(content)

	if err := s.Write(relPath, content); err != nil {
		return nil, err
	}

	return &PatchResult{Content: content, Receipt: rec.String()}, nil
}

// extractTitle extracts the title field from YAML frontmatter bytes.
func extractTitle(data []byte) string {
	content := string(data)
	if !strings.HasPrefix(content, "---\n") {
		return ""
	}

	end := strings.Index(content[4:], "\n---")
	if end < 0 {
		return ""
	}

	fm := content[4 : 4+end]
	for _, line := range strings.Split(fm, "\n") {
		if strings.HasPrefix(line, "title:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "title:"))
			if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
				val = val[1 : len(val)-1]
			}
			return val
		}
	}

	return ""
}
