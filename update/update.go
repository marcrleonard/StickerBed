// Package update tells the desktop app when a newer release is out. It
// asks GitHub for the latest release of the core's repository and compares
// its tag with the running version. It never downloads or installs
// anything: the app shows a link to the release page.
package update

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LatestURL is GitHub's address for the latest release.
const LatestURL = "https://api.github.com/repos/marcrleonard/StickerBed/releases/latest"

// ReleasesURL is the page that lists every release.
const ReleasesURL = "https://github.com/marcrleonard/StickerBed/releases/latest"

// Release is a newer release than the running one.
type Release struct {
	Version string `json:"version"` // without the "v", such as "0.3.0"
	URL     string `json:"url"`     // its page on GitHub
	// Assets are its files' download addresses by name.
	Assets map[string]string `json:"-"`
}

// Checker asks at most once per Every and remembers the answer.
type Checker struct {
	Current string // the running version, such as "v0.2.1" or "v0.2.1-3-gabc123"
	URL     string // LatestURL, or a test server
	Client  *http.Client
	Every   time.Duration
	Key     ed25519.PublicKey // PublicKey, or a test key

	mu      sync.Mutex
	checked time.Time
	latest  *Release
}

// New returns a checker for the running version that asks once a day.
func New(current string) *Checker {
	return &Checker{
		Current: current,
		URL:     LatestURL,
		Client:  &http.Client{Timeout: 10 * time.Second},
		Every:   24 * time.Hour,
	}
}

// Enabled reports whether the running version is a release this can
// compare with; development builds ("dev", a bare commit) never check.
func (c *Checker) Enabled() bool {
	if c == nil {
		return false
	}
	_, ok := parse(c.Current)
	return ok
}

// Newer returns the latest release when it's newer than the running
// version, or nil. It asks GitHub only when the last answer is older than
// Every, or when force is set (Check for Updates in the menu).
func (c *Checker) Newer(ctx context.Context, force bool) (*Release, error) {
	if !c.Enabled() {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && !c.checked.IsZero() && time.Since(c.checked) < c.Every {
		return c.latest, nil
	}
	tag, page, assets, err := c.fetch(ctx)
	if err != nil {
		return nil, err
	}
	c.checked = time.Now()
	c.latest = nil
	if IsNewer(tag, c.Current) {
		c.latest = &Release{Version: strings.TrimPrefix(tag, "v"), URL: page, Assets: assets}
	}
	return c.latest, nil
}

func (c *Checker) fetch(ctx context.Context) (tag, page string, assets map[string]string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return "", "", nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Stickerbed/"+strings.TrimPrefix(c.Current, "v"))
	res, err := c.Client.Do(req)
	if err != nil {
		return "", "", nil, fmt.Errorf("check for updates: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", "", nil, fmt.Errorf("check for updates: GitHub answered %s", res.Status)
	}
	var body struct {
		Tag    string `json:"tag_name"`
		Page   string `json:"html_url"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return "", "", nil, fmt.Errorf("check for updates: %w", err)
	}
	// Only GitHub's own release pages are opened, whatever the answer says.
	if !strings.HasPrefix(body.Page, "https://github.com/marcrleonard/StickerBed/releases/") {
		body.Page = ReleasesURL
	}
	// Files are downloaded only from the release itself (or, when trying
	// it out, from the test server). Their signature is checked anyway.
	assets = map[string]string{}
	prefix := "https://github.com/marcrleonard/StickerBed/releases/download/" + body.Tag + "/"
	if c.URL != LatestURL {
		prefix = strings.TrimSuffix(c.URL, "/latest") + "/"
	}
	for _, a := range body.Assets {
		if strings.HasPrefix(a.URL, prefix) {
			assets[a.Name] = a.URL
		}
	}
	return body.Tag, body.Page, assets, nil
}

// IsNewer reports whether release tag is a newer version than current.
// Either may start with "v"; a build after a tag ("v0.2.1-3-gabc123") counts
// as that tag. Tags that aren't versions are never newer.
func IsNewer(tag, current string) bool {
	t, ok1 := parse(tag)
	c, ok2 := parse(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range t {
		if t[i] != c[i] {
			return t[i] > c[i]
		}
	}
	return false
}

// parse reads "v1.2.3" (with or without the "v", and anything after a
// "-" ignored) as three numbers.
func parse(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	v, _, _ = strings.Cut(v, "-")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
