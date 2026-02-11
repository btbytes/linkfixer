# Link Checker

A Go tool that recursively scans markdown and HTML files, checks for broken links (404s), and automatically replaces them with archived versions from the Wayback Machine.

## Features

- Recursively scans directories for `.md`, `.markdown`, `.html`, and `.htm` files
- Extracts links from markdown (`[text](url)`) and HTML (`<a href="url">`) syntax
- Checks if links return 404 or server errors
- Automatically finds the oldest archived version on web.archive.org
- Updates files in-place with fixed links
- Tracks state to avoid reprocessing unchanged files

## Usage

```bash
go run linkchecker.go <directory>
```

Or build and run:

```bash
go build -o linkchecker linkchecker.go
./linkchecker <directory>
```

## State File

The tool maintains a `.linkchecker_state.json` file that tracks:
- File hashes to detect changes
- Last run timestamp
- Original → fixed link mappings

This ensures that unchanged files are skipped on subsequent runs.

## Example Output

```
Processing ./docs/guide.md...
  Fixed: https://example.com/broken-page -> https://web.archive.org/web/20150101120000/https://example.com/broken-page
  Updated ./docs/guide.md
Skipping ./docs/README.md (unchanged)

Link checking complete!
```

## How It Works

1. **Discovery**: Walks the directory tree finding all markdown and HTML files
2. **Hash Check**: Calculates SHA256 hash of each file to detect changes
3. **Link Extraction**: Uses regex patterns to find URLs in each file
4. **Validation**: Makes HTTP HEAD/GET requests to check if links are accessible
5. **Archive Lookup**: For 404s, queries the Wayback Machine CDX API for the oldest snapshot
6. **Update**: Replaces broken links with archived versions and saves the file


## AI Note

Written using `kimi-k2.5-free` with Opencode.

## License

MIT
