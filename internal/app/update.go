package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"xchaos/internal/proto"
)

// ReleasesURL is the GitHub page that lists every xChaos release.
const ReleasesURL = "https://github.com/schultzapps/xChaos/releases"

const latestReleaseAPI = "https://api.github.com/repos/schultzapps/xChaos/releases/latest"

// UpdateInfo describes the newest published release.
type UpdateInfo struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Published string `json:"published"`
	Notes     string `json:"notes"`
	Newer     bool   `json:"newer"`
}

// CheckForUpdate asks GitHub for the latest release. Only called when the
// user presses "Check for updates".
func CheckForUpdate() (UpdateInfo, error) {
	return checkForUpdate(latestReleaseAPI, proto.AppVersion)
}

func checkForUpdate(apiURL, current string) (UpdateInfo, error) {
	info := UpdateInfo{Current: current, URL: ReleasesURL}
	req, err := http.NewRequest(http.MethodGet, apiURL, nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "xChaos/"+current)
	cl := &http.Client{
		Timeout: 8 * time.Second,
		// Never follow a redirect away from the GitHub API.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := cl.Do(req)
	if err != nil {
		return info, errors.New("couldn't reach GitHub")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return info, errors.New("no releases published yet")
	case resp.StatusCode != http.StatusOK:
		return info, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel struct {
		Tag       string `json:"tag_name"`
		Name      string `json:"name"`
		URL       string `json:"html_url"`
		Published string `json:"published_at"`
		Body      string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil || rel.Tag == "" {
		return info, errors.New("unexpected answer from GitHub")
	}
	info.Latest = strings.TrimPrefix(rel.Tag, "v")
	info.Name = rel.Name
	// Only link to this project's own release pages.
	if strings.HasPrefix(rel.URL, ReleasesURL+"/") {
		info.URL = rel.URL
	}
	info.Published = rel.Published
	info.Notes = strings.TrimSpace(rel.Body)
	if len(info.Notes) > 4000 {
		info.Notes = info.Notes[:4000] + "…"
	}
	info.Newer = newerVersion(info.Latest, current)
	return info, nil
}

// newerVersion reports whether version a is newer than b. Versions are
// dotted numbers ("0.1.10"); a leading "v" and any "-suffix" are ignored.
func newerVersion(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}
