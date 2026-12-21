package console

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"still-wanna-dance/internal/buildinfo"
)

const (
	updateTimeout      = 12 * time.Second
	maxReleaseBytes    = 8 << 20
	maxGitHubRedirects = 3
	githubAPI          = "https://api.github.com"
	releasesQuery      = "/releases?per_page=100"
)

type updateStatus struct {
	Checking      bool   `json:"checking"`
	Result        string `json:"result"` // unknown, current or available
	Reason        string `json:"reason,omitempty"`
	CheckedAt     string `json:"checkedAt,omitempty"`
	LatestVersion string `json:"latestVersion,omitempty"`
	ReleaseURL    string `json:"releaseURL,omitempty"`
	RepositoryURL string `json:"repositoryURL,omitempty"`
	StartupNotice bool   `json:"startupNotice,omitempty"`
	retryAt       time.Time
}

var releasesAPI = githubAPI + "/repositories/" + buildinfo.RepositoryID + releasesQuery
var validRepository = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)

// The ID selects the project. Only expose a GitHub release page for the
// selected tag. GitHub's docs and live responses use different tag paths.
var releasePage = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+)/releases/(?:tag/)?([^/?#]+)$`)

func validRepositoryName(name string) bool {
	return validRepository.MatchString(name) && !strings.HasSuffix(name, "/.") && !strings.HasSuffix(name, "/..")
}

func releaseRepository(page, tag string) string {
	match := releasePage.FindStringSubmatch(page)
	if match == nil || !validRepositoryName(match[1]) {
		return ""
	}
	if decoded, err := url.PathUnescape(match[2]); err != nil || decoded != tag {
		return ""
	}
	return "https://github.com/" + match[1]
}

// A plain 403 can be a permissions or network policy error. GitHub signals
// quota exhaustion with a zero remaining count or an explicit retry delay.
func githubRetryAt(resp *http.Response, now time.Time) time.Time {
	exhausted := resp.Header.Get("X-RateLimit-Remaining") == "0"
	delay := resp.Header.Get("Retry-After")
	if resp.StatusCode != http.StatusTooManyRequests && !(resp.StatusCode == http.StatusForbidden && (exhausted || delay != "")) {
		return time.Time{}
	}
	retry := now
	if seconds, err := strconv.ParseInt(delay, 10, 32); err == nil && seconds > 0 {
		retry = now.Add(time.Duration(seconds) * time.Second)
	}
	if exhausted {
		reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64)
		if err == nil && time.Unix(reset, 0).After(retry) {
			retry = time.Unix(reset, 0)
		}
	}
	if retry.Equal(now) {
		return now.Add(time.Minute)
	}
	return retry
}

// A status of zero means transport or decoding failure. Only an explicit
// missing endpoint can trigger the compatibility lookup, never a failed read.
func (s *updateStatus) getGitHub(ctx context.Context, client *http.Client, endpoint string, dst any) (int, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Still-Wanna-Dance")
	resp, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		s.retryAt = githubRetryAt(resp, time.Now())
		if !s.retryAt.IsZero() {
			s.Reason = "rate_limited"
		}
		return resp.StatusCode, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseBytes+1))
	if err != nil || len(body) > maxReleaseBytes || json.Unmarshal(body, dst) != nil {
		return 0, false
	}
	return http.StatusOK, strings.Contains(resp.Header.Get("Link"), `rel="next"`)
}

// An empty name denotes the fixed numeric ID. Never switch resource types or
// accept another numeric ID, even when the redirect stays on api.github.com.
func githubRedirectRepo(u *url.URL, suffix string) (string, bool) {
	if u.Scheme != "https" || u.Host != "api.github.com" || u.User != nil || u.Fragment != "" {
		return "", false
	}
	path, ok := strings.CutSuffix(u.EscapedPath(), suffix)
	if !ok {
		return "", false
	}
	if path == "/repositories/"+buildinfo.RepositoryID {
		return "", true
	}
	name, named := strings.CutPrefix(path, "/repos/")
	return name, named && validRepositoryName(name)
}

func (s *updateStatus) resolveRepositoryName(ctx context.Context, client *http.Client, name string) string {
	lookup := *client
	lookup.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if _, ok := githubRedirectRepo(req.URL, ""); !ok || len(via) > maxGitHubRedirects {
			return http.ErrUseLastResponse
		}
		req.URL.RawQuery = ""
		return nil
	}
	var project struct {
		ID       json.Number `json:"id"`
		FullName string      `json:"full_name"`
	}
	status, _ := s.getGitHub(ctx, &lookup, githubAPI+"/repos/"+name, &project)
	if status != http.StatusOK || project.ID.String() != buildinfo.RepositoryID || !validRepositoryName(project.FullName) {
		return ""
	}
	return project.FullName
}

type githubRelease struct {
	Tag        string `json:"tag_name"`
	Page       string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

func (s *updateStatus) getReleasePage(ctx context.Context, client *http.Client, repo string, page int) ([]githubRelease, string, bool) {
	// Let net/http resolve Location, then close the response before checking a
	// new name. Rebuild the query locally so a redirect cannot change the page.
	var target *url.URL
	lookup := *client
	lookup.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		target = req.URL
		return http.ErrUseLastResponse
	}
	tried := make(map[string]bool)
	for !tried[repo] {
		tried[repo] = true
		endpoint := releasesAPI
		if repo != "" {
			endpoint = githubAPI + "/repos/" + repo + releasesQuery
		}
		target = nil
		var releases []githubRelease
		status, more := s.getGitHub(ctx, &lookup, endpoint+"&page="+strconv.Itoa(page), &releases)
		if status == http.StatusOK {
			return releases, repo, more
		}
		if len(tried) > maxGitHubRedirects {
			break
		}
		if target != nil {
			next, ok := githubRedirectRepo(target, "/releases")
			if !ok || tried[next] {
				break
			}
			repo = next
		} else if page == 1 && len(tried) == 1 && repo == "" && (status == http.StatusNotFound || status == http.StatusGone) {
			repo = buildinfo.Repository
		} else {
			break
		}
		if repo != "" {
			repo = s.resolveRepositoryName(ctx, client, repo)
			if repo == "" {
				break
			}
		}
	}
	return nil, "", false
}

func checkLatestRelease(ctx context.Context, client *http.Client, build buildinfo.Info) updateStatus {
	result := updateStatus{Result: "unknown", Reason: "failed"}
	var latest githubRelease
	var repo, latestRepo string
	for page := 1; ; page++ {
		releases, resolved, more := result.getReleasePage(ctx, client, repo, page)
		if releases == nil {
			return result
		}
		repo = resolved
		for _, candidate := range releases {
			if candidate.Draft || candidate.Prerelease || !semver.IsValid(candidate.Tag) ||
				semver.Canonical(candidate.Tag)+semver.Build(candidate.Tag) != candidate.Tag || semver.Prerelease(candidate.Tag) != "" {
				continue
			}
			if latest.Tag == "" || semver.Compare(candidate.Tag, latest.Tag) > 0 {
				latest, latestRepo = candidate, repo
			}
		}
		// Follow GitHub's pagination signal but construct the next URL locally.
		if !more {
			break
		}
	}
	if latest.Tag == "" {
		result.Reason = "not_found"
		return result
	}
	projectURL := releaseRepository(latest.Page, latest.Tag)
	if projectURL == "" || latestRepo != "" && !strings.EqualFold(projectURL, "https://github.com/"+latestRepo) {
		return result
	}
	result.RepositoryURL = projectURL
	if !semver.IsValid(build.Version) {
		result.Reason = "version"
		return result
	}
	result.Reason = ""
	result.Result = "current"
	if semver.Compare(latest.Tag, build.Version) > 0 {
		result.Result = "available"
		result.LatestVersion = latest.Tag
		result.ReleaseURL = latest.Page
	}
	return result
}

// StartUpdateCheck requests exactly one automatic check for this process. If
// consent is pending, acceptTerms starts it after the active network is ready.
func (c *Console) StartUpdateCheck() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.updateAutoRequested = true
	c.startPendingUpdateCheckLocked()
}

func (c *Console) startPendingUpdateCheckLocked() {
	if !c.updateAutoRequested || c.updateAutoStarted || c.closing || !c.terms.valid() || c.client == nil {
		return
	}
	c.updateAutoStarted = true
	c.startUpdateCheckLocked(true)
}

// Caller holds mu. Concurrent manual requests share the in-flight check.
func (c *Console) startUpdateCheckLocked(automatic bool) <-chan struct{} {
	if c.updateDone != nil {
		return c.updateDone
	}
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	done := make(chan struct{})
	client, build := c.client, buildinfo.Current()
	c.update.Checking = true
	c.updateCancel, c.updateDone = cancel, done
	go func() {
		defer cancel()
		result := checkLatestRelease(ctx, client, build)
		result.CheckedAt = time.Now().UTC().Format(time.RFC3339Nano)
		c.mu.Lock()
		if !c.closing {
			if result.RepositoryURL == "" {
				result.RepositoryURL = c.update.RepositoryURL
			}
			c.update = result
			if automatic && result.Result == "available" {
				c.updateNotice = result.LatestVersion
			}
		}
		c.updateCancel, c.updateDone = nil, nil
		close(done)
		c.mu.Unlock()
	}()
	return done
}

func (c *Console) updateSnapshotLocked() updateStatus {
	result := c.update
	if result.Result == "" {
		result.Result = "unknown"
	}
	result.StartupNotice = c.updateNotice != ""
	return result
}

func (c *Console) serveUpdateCheck(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	if c.closing || c.client == nil {
		c.mu.Unlock()
		http.Error(w, "检查暂不可用", http.StatusServiceUnavailable)
		return
	}
	if time.Now().Before(c.update.retryAt) {
		result := c.updateSnapshotLocked()
		c.mu.Unlock()
		writeJSON(w, result)
		return
	}
	done := c.startUpdateCheckLocked(false)
	c.mu.Unlock()
	select {
	case <-done:
		c.mu.Lock()
		result := c.updateSnapshotLocked()
		c.mu.Unlock()
		writeJSON(w, result)
	case <-r.Context().Done():
	}
}

// Claim the automatic notice once across all WebUI tabs and page reloads.
func (c *Console) serveUpdateNotice(w http.ResponseWriter) {
	c.mu.Lock()
	version := c.updateNotice
	c.updateNotice = ""
	c.mu.Unlock()
	writeJSON(w, struct {
		Version string `json:"version,omitempty"`
	}{version})
}
