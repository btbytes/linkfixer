package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// LinkState tracks the state of processed files
type LinkState struct {
	Files map[string]FileState `json:"files"`
}

// FileState tracks the state of a single file
type FileState struct {
	Hash    string            `json:"hash"`
	LastRun time.Time         `json:"last_run"`
	Links   map[string]string `json:"links"` // original -> fixed
}

// LinkCheckResult represents the result of checking a link
type LinkCheckResult struct {
	Original string
	Fixed    string
	IsBroken bool
}

const stateFile = ".linkfixer_state.json"

var (
	// Regex patterns for extracting links
	markdownLinkPattern = regexp.MustCompile(`\[([^\]]+)\]\(([^\)]+)\)`)
	htmlLinkPattern     = regexp.MustCompile(`<a[^>]+href=["']([^"']+)["']`)
	urlPattern          = regexp.MustCompile(`https?://[^\s\)\"\'>\]]+`)
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "Usage: %s <directory>\n", os.Args[0])
		os.Exit(1)
	}

	rootDir := os.Args[1]

	// Load state
	state, err := loadState()
	if err != nil {
		fmt.Printf("Warning: Could not load state file: %v\n", err)
		state = &LinkState{Files: make(map[string]FileState)}
	}

	// Find all markdown and HTML files
	files, err := findFiles(rootDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error finding files: %v\n", err)
		os.Exit(1)
	}

	// Process each file
	for _, file := range files {
		if err := processFile(file, state); err != nil {
			fmt.Fprintf(os.Stderr, "Error processing %s: %v\n", file, err)
		}
	}

	// Save state
	if err := saveState(state); err != nil {
		fmt.Fprintf(os.Stderr, "Error saving state: %v\n", err)
	}

	fmt.Println("\nLink checking complete!")
}

func findFiles(root string) ([]string, error) {
	var files []string

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if info.IsDir() {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".md" || ext == ".markdown" || ext == ".html" || ext == ".htm" {
			files = append(files, path)
		}

		return nil
	})

	return files, err
}

func processFile(filePath string, state *LinkState) error {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("reading file: %w", err)
	}

	// Calculate hash
	hash := calculateHash(content)

	// Check if file needs processing
	if fileState, exists := state.Files[filePath]; exists {
		if fileState.Hash == hash {
			fmt.Printf("Skipping %s (unchanged)\n", filePath)
			return nil
		}
	}

	fmt.Printf("Processing %s...\n", filePath)

	// Extract links based on file type
	var links []string
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext == ".md" || ext == ".markdown" {
		links = extractMarkdownLinks(string(content))
	} else {
		links = extractHTMLLinks(string(content))
	}

	if len(links) == 0 {
		// Update state even if no links found
		state.Files[filePath] = FileState{
			Hash:    hash,
			LastRun: time.Now(),
			Links:   make(map[string]string),
		}
		return nil
	}

	// Check each link
	linkMap := make(map[string]string)
	updatedContent := string(content)
	changes := false

	for _, link := range links {
		// Skip non-HTTP links
		if !strings.HasPrefix(link, "http://") && !strings.HasPrefix(link, "https://") {
			continue
		}

		// Skip archive.org links
		if strings.Contains(link, "web.archive.org") {
			continue
		}

		result := checkAndFixLink(link)
		linkMap[link] = result.Fixed

		if result.IsBroken && result.Fixed != "" {
			fmt.Printf("  Fixed: %s -> %s\n", link, result.Fixed)
			updatedContent = strings.ReplaceAll(updatedContent, link, result.Fixed)
			changes = true
		}
	}

	// Write updated content if changes were made
	if changes {
		if err := os.WriteFile(filePath, []byte(updatedContent), 0644); err != nil {
			return fmt.Errorf("writing file: %w", err)
		}
		fmt.Printf("  Updated %s\n", filePath)
		// Recalculate hash after changes
		hash = calculateHash([]byte(updatedContent))
	}

	// Update state
	state.Files[filePath] = FileState{
		Hash:    hash,
		LastRun: time.Now(),
		Links:   linkMap,
	}

	return nil
}

func extractMarkdownLinks(content string) []string {
	var links []string
	matches := markdownLinkPattern.FindAllStringSubmatch(content, -1)
	for _, match := range matches {
		if len(match) > 2 {
			link := match[2]
			// Clean up the link
			link = strings.TrimSpace(link)
			if isValidURL(link) {
				links = append(links, link)
			}
		}
	}
	return links
}

func extractHTMLLinks(content string) []string {
	var links []string
	matches := htmlLinkPattern.FindAllStringSubmatch(content, -1)
	for _, match := range matches {
		if len(match) > 1 {
			link := match[1]
			link = strings.TrimSpace(link)
			if isValidURL(link) {
				links = append(links, link)
			}
		}
	}
	return links
}

func isValidURL(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

func checkAndFixLink(link string) LinkCheckResult {
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}

	// Try HEAD request first
	req, err := http.NewRequest("HEAD", link, nil)
	if err != nil {
		return LinkCheckResult{Original: link, IsBroken: true}
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36")

	resp, err := client.Do(req)
	if err != nil || resp.StatusCode == http.StatusNotFound || resp.StatusCode >= 500 {
		// Try GET request as fallback
		req, _ = http.NewRequest("GET", link, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36")
		resp, err = client.Do(req)
		if err != nil || resp.StatusCode == http.StatusNotFound || resp.StatusCode >= 500 {
			// Try to find on web.archive.org
			fixed := findOnWaybackMachine(link)
			return LinkCheckResult{
				Original: link,
				Fixed:    fixed,
				IsBroken: true,
			}
		}
	}

	if resp != nil {
		defer resp.Body.Close()
	}

	return LinkCheckResult{Original: link, IsBroken: false}
}

func findOnWaybackMachine(link string) string {
	// Wayback Machine API endpoint for finding oldest snapshot
	apiURL := fmt.Sprintf("http://web.archive.org/web/20050101/%s", link)

	client := &http.Client{
		Timeout: 15 * time.Second,
	}

	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return ""
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36")

	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	// If we got redirected, the final URL is the archived version
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL := resp.Request.URL.String()
		// Only return if it's actually an archive.org URL
		if strings.Contains(finalURL, "web.archive.org") && finalURL != apiURL {
			return finalURL
		}
	}

	// Try the CDX API for more control
	cdxURL := fmt.Sprintf("http://web.archive.org/cdx/search/cdx?url=%s&output=json&fl=timestamp,original&sort=oldest&limit=1", url.QueryEscape(link))

	req, err = http.NewRequest("GET", cdxURL, nil)
	if err != nil {
		return ""
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36")

	resp, err = client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return ""
	}

	// Parse CDX response
	var results [][]string
	if err := json.Unmarshal(body, &results); err != nil {
		return ""
	}

	// Skip header row if present
	for i, result := range results {
		if i == 0 && len(result) > 0 && result[0] == "timestamp" {
			continue
		}
		if len(result) >= 2 {
			timestamp := result[0]
			return fmt.Sprintf("https://web.archive.org/web/%s/%s", timestamp, link)
		}
	}

	return ""
}

func calculateHash(content []byte) string {
	hash := sha256.Sum256(content)
	return fmt.Sprintf("%x", hash)
}

func loadState() (*LinkState, error) {
	data, err := os.ReadFile(stateFile)
	if err != nil {
		if os.IsNotExist(err) {
			return &LinkState{Files: make(map[string]FileState)}, nil
		}
		return nil, err
	}

	var state LinkState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, err
	}

	if state.Files == nil {
		state.Files = make(map[string]FileState)
	}

	return &state, nil
}

func saveState(state *LinkState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(stateFile, data, 0644)
}
