package console

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"still-wanna-dance/internal/buildinfo"
)

const fixtureRepoName = "next-owner/dance.app"
const fixtureRepository = "https://github.com/" + fixtureRepoName

func releaseList(tag string) string {
	return `[{"tag_name":"` + tag + `","html_url":"` + fixtureRepository + `/releases/tag/` + tag + `"}]`
}

type updateTransport func(*http.Request) (*http.Response, error)

func (f updateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func releaseResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func updateRedirect(code int, location string) *http.Response {
	resp := releaseResponse(code, "")
	resp.Header.Set("Location", location)
	return resp
}

func updateRepositoryResponse(name string) *http.Response {
	return releaseResponse(http.StatusOK, `{"id":`+buildinfo.RepositoryID+`,"full_name":"`+name+`"}`)
}

func TestCheckLatestRelease(t *testing.T) {
	for _, tc := range []struct {
		name, build, kind, body, result, reason, version string
		status                                           int
	}{
		{"beta to stable", "v1.7.0-beta.1", "prerelease", releaseList("v1.7.0"), "available", "", "v1.7.0", 200},
		{"rc to stable with metadata", "v1.7.0-rc.1", "prerelease", releaseList("v1.7.0+build-1"), "available", "", "v1.7.0+build-1", 200},
		{"metadata has no precedence", "v1.7.0+1", "formal", releaseList("v1.7.0+2"), "current", "", "", 200},
		{"same version", "v1.0.0", "formal", releaseList("v1.0.0"), "current", "", "", 200},
		{"newer local beta", "v1.1.0-beta.1", "formal", releaseList("v1.0.0"), "current", "", "", 200},
		{"numeric comparison", "v1.0.9", "formal", releaseList("v1.0.10"), "available", "", "v1.0.10", 200},
		{"development", "v0.1.0", "development", releaseList("v1.0.0"), "available", "", "v1.0.0", 200},
		{"dev to stable ignores prereleases", "v1.0.0-dev", "development", `[{"tag_name":"v1.1.0","prerelease":true},{"tag_name":"v3.0.0-beta"},{"tag_name":"v1.0.0","html_url":"https://github.com/next-owner/dance.app/releases/tag/v1.0.0"}]`, "available", "", "v1.0.0", 200},
		{"invalid local version", "dev", "rebuild", releaseList("v1.0.0"), "unknown", "version", "", 200},
		{"no release", "v1.0.0", "formal", `[]`, "unknown", "not_found", "", 200},
		{"access denied", "v1.0.0", "formal", `forbidden`, "unknown", "failed", "", 403},
		{"malformed JSON", "v1.0.0", "formal", `{`, "unknown", "failed", "", 200},
		{"unversioned release", "v1.0.0", "formal", `[{"tag_name":"evidence-1"}]`, "unknown", "not_found", "", 200},
		{"prerelease", "v1.0.0", "formal", `[{"tag_name":"v2.0.0-beta.1","prerelease":true}]`, "unknown", "not_found", "", 200},
		{"draft", "v1.0.0", "formal", `[{"tag_name":"v2.0.0","draft":true}]`, "unknown", "not_found", "", 200},
		{"mixed releases", "v1.0.0", "formal", `[{"tag_name":"v2.0.0-beta.1","prerelease":true},{"tag_name":"v1.1.0","html_url":"https://github.com/next-owner/dance.app/releases/tag/v1.1.0"},{"tag_name":"evidence-1"},{"tag_name":"v1.0.2"}]`, "available", "", "v1.1.0", 200},
		{"oversized response", "v1.0.0", "formal", strings.Repeat("x", maxReleaseBytes+1), "unknown", "failed", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://api.github.com/repositories/1402107630/releases?per_page=100&page=1" || r.Header.Get("User-Agent") == "" || r.Header.Get("Accept") != "application/vnd.github+json" {
					t.Errorf("unexpected request: %v %v", r.URL, r.Header)
				}
				return releaseResponse(tc.status, tc.body), nil
			})}
			got := checkLatestRelease(context.Background(), client, buildinfo.Info{Version: tc.build, Kind: tc.kind})
			if got.Result != tc.result || got.Reason != tc.reason || got.LatestVersion != tc.version {
				t.Fatalf("result = %+v", got)
			}
			if (got.Result == "current" || got.Result == "available" || got.Reason == "version") && got.RepositoryURL != fixtureRepository {
				t.Fatalf("unexpected project link: %q", got.RepositoryURL)
			}
			if tc.version != "" && got.ReleaseURL != fixtureRepository+"/releases/tag/"+tc.version {
				t.Fatalf("unexpected release link: %q", got.ReleaseURL)
			}
		})
	}
}

func TestReleaseLinksAreBoundToTheSelectedTag(t *testing.T) {
	const page = fixtureRepository + "/releases/tag/v2.0.0"
	for _, link := range []string{
		"", "http://github.com/o/r/releases/tag/v2.0.0", "https://github.com.invalid/o/r/releases/tag/v2.0.0",
		"https://github.com@invalid.test/o/r/releases/tag/v2.0.0", "https://user@github.com/o/r/releases/tag/v2.0.0",
		"https://github.com:443/o/r/releases/tag/v2.0.0", "https://github.com/o/../releases/tag/v2.0.0",
		"https://github.com/o%2Fr/r/releases/tag/v2.0.0", page + "?other", page + "#anchor", page + "/extra",
		"https://github.com/o/r/releases/download/v2.0.0", page + ".1",
	} {
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			// A broken link for the newest version must not offer an older one.
			body := `[{"tag_name":"v1.1.0","html_url":"` + fixtureRepository + `/releases/tag/v1.1.0"},{"tag_name":"v2.0.0","html_url":"` + link + `"}]`
			return releaseResponse(200, body), nil
		})}
		got := checkLatestRelease(t.Context(), client, buildinfo.Info{Version: "v1.0.0"})
		if got.Result != "unknown" || got.Reason != "failed" || got.ReleaseURL != "" || got.RepositoryURL != "" {
			t.Fatalf("bad link %q: %+v", link, got)
		}
	}
	if releaseRepository(fixtureRepository+"/releases/v2.0.0", "v2.0.0") != fixtureRepository {
		t.Fatal("documented GitHub release URL was rejected")
	}
	if releaseRepository(page+"%2Bbuild.1", "v2.0.0+build.1") != fixtureRepository {
		t.Fatal("encoded build metadata was rejected")
	}
}

func TestUpdateNamedFallbackAfterTransfer(t *testing.T) {
	const project = githubAPI + "/repos/" + fixtureRepoName
	for _, missing := range []int{http.StatusNotFound, http.StatusGone} {
		metadata := project
		if missing == http.StatusGone {
			metadata = githubAPI + "/repositories/" + buildinfo.RepositoryID
		}
		var requests []string
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			requests = append(requests, r.URL.String())
			switch r.URL.String() {
			case releasesAPI + "&page=1":
				return releaseResponse(missing, ""), nil
			case githubAPI + "/repos/" + buildinfo.Repository:
				return updateRedirect(http.StatusMovedPermanently, metadata), nil
			case metadata:
				return updateRepositoryResponse(fixtureRepoName), nil
			case project + releasesQuery + "&page=1":
				resp := releaseResponse(200, releaseList("v1.1.0"))
				resp.Header.Set("Link", `<https://invalid.test>; rel="next"`)
				return resp, nil
			case project + releasesQuery + "&page=2":
				return releaseResponse(200, releaseList("v2.0.0")), nil
			default:
				t.Fatalf("unexpected request: %v", r.URL)
				return nil, nil
			}
		}), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		got := checkLatestRelease(t.Context(), client, buildinfo.Info{Version: "v1.0.0"})
		if len(requests) != 5 || got.Result != "available" || got.LatestVersion != "v2.0.0" || got.RepositoryURL != fixtureRepository {
			t.Fatalf("fallback: %+v, requests %v", got, requests)
		}
	}
}

func TestUpdateReleaseRedirectChecksNameAndKeepsPagination(t *testing.T) {
	const project = githubAPI + "/repos/" + fixtureRepoName
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			var requested []string
			client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
				requested = append(requested, r.URL.String())
				switch r.URL.String() {
				case releasesAPI + "&page=1":
					return updateRedirect(code, "/repos/next-owner/dance.app/releases?page=99&per_page=1"), nil
				case project:
					return updateRepositoryResponse(fixtureRepoName), nil
				case project + releasesQuery + "&page=1":
					resp := releaseResponse(200, releaseList("v1.1.0"))
					resp.Header.Set("Link", `<https://invalid.test>; rel="next"`)
					return resp, nil
				case project + releasesQuery + "&page=2":
					return updateRedirect(301, githubAPI+"/repositories/"+buildinfo.RepositoryID+"/releases"), nil
				case releasesAPI + "&page=2":
					return releaseResponse(200, releaseList("v2.0.0")), nil
				}
				t.Fatalf("unexpected request: %s", r.URL)
				return nil, nil
			}), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			got := checkLatestRelease(t.Context(), client, buildinfo.Info{Version: "v1.0.0"})
			if len(requested) != 5 || got.Result != "available" || got.LatestVersion != "v2.0.0" || got.RepositoryURL != fixtureRepository {
				t.Fatalf("result %+v, requests %v", got, requested)
			}
			if client.CheckRedirect(httptest.NewRequest(http.MethodGet, project, nil), nil) != http.ErrUseLastResponse {
				t.Fatal("changed shared redirect policy")
			}
		})
	}
}

func TestUpdateReleaseRedirectLimit(t *testing.T) {
	// Each new name costs one metadata check and one release request. A cycle
	// must stop before repeating either request.
	for _, cycle := range []bool{false, true} {
		calls := 0
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if !strings.HasSuffix(r.URL.Path, "/releases") {
				return updateRepositoryResponse(strings.TrimPrefix(r.URL.Path, "/repos/")), nil
			}
			if cycle && calls > 1 {
				return updateRedirect(301, releasesAPI), nil
			}
			return updateRedirect(301, "/repos/owner/project-"+strconv.Itoa(calls)+"/releases"), nil
		})}
		got := checkLatestRelease(t.Context(), client, buildinfo.Info{Version: "v1.0.0"})
		want := 1 + 2*maxGitHubRedirects
		if cycle {
			want = 3
		}
		if calls != want || got.Reason != "failed" || got.ReleaseURL != "" {
			t.Fatalf("cycle=%v: calls %d, result %+v", cycle, calls, got)
		}
	}
}

func TestUpdateReleaseRedirectRejectsUnexpectedTargets(t *testing.T) {
	for _, location := range []string{
		"http://api.github.com/repos/new/repo/releases",
		"https://api.github.com.invalid/repos/new/repo/releases",
		"https://user@api.github.com/repos/new/repo/releases",
		"https://api.github.com:8443/repos/new/repo/releases",
		"/repositories/1/releases", "/repos/new/repo", "/repos/new/repo/releases/latest",
		"/repos/new%2Frepo/releases", "/repos/new/repo/releases#fragment", releasesAPI,
	} {
		calls := 0
		client := &http.Client{Transport: updateTransport(func(*http.Request) (*http.Response, error) {
			calls++
			return updateRedirect(301, location), nil
		})}
		got := checkLatestRelease(t.Context(), client, buildinfo.Info{Version: "v1.0.0"})
		if calls != 1 || got.Reason != "failed" || got.RepositoryURL != "" || got.ReleaseURL != "" {
			t.Fatalf("target %q: calls %d, result %+v", location, calls, got)
		}
	}
}

func checkUpdateFailure(t *testing.T, got updateStatus, limited bool) {
	t.Helper()
	reason := "failed"
	if limited {
		reason = "rate_limited"
	}
	waiting := !got.retryAt.IsZero()
	if got.Result != "unknown" || got.Reason != reason || waiting != limited {
		t.Fatalf("expected %s, got %+v", reason, got)
	}
}

func TestUpdateReleaseRedirectRejectsWrongIdentityAndPreservesRateLimit(t *testing.T) {
	for _, code := range []int{200, 429} {
		calls := 0
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return updateRedirect(302, "/repos/other/project/releases"), nil
			}
			if r.URL.Path != "/repos/other/project" {
				t.Fatalf("unverified release request: %s", r.URL)
			}
			return releaseResponse(code, `{"id":1,"full_name":"other/project"}`), nil
		})}
		got := checkLatestRelease(t.Context(), client, buildinfo.Info{Version: "v1.0.0"})
		checkUpdateFailure(t, got, code == http.StatusTooManyRequests)
		if calls != 2 {
			t.Fatalf("code %d: calls %d, result %+v", code, calls, got)
		}
	}
}

func TestUpdateFallbackRejectsUnverifiedRepository(t *testing.T) {
	for _, tc := range []struct {
		body, redirect string
		calls          int
	}{
		{`{"id":1,"full_name":"other/project"}`, "", 2},
		{`{"id":` + buildinfo.RepositoryID + `,"full_name":"other/.."}`, "", 2},
		{`{"id":` + buildinfo.RepositoryID + `,"full_name":"mismatched/project"}`, "", 3},
		{"", "https://api.github.com.invalid/repos/user/repo", 2},
		{"", "https://api.github.com/repositories/1", 2},
		{"", "/repos/other/project/releases", 2},
	} {
		calls := 0
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			switch calls {
			case 1:
				return releaseResponse(http.StatusNotFound, ""), nil
			case 2:
				if tc.redirect != "" {
					return updateRedirect(301, tc.redirect), nil
				}
				return releaseResponse(200, tc.body), nil
			default:
				return releaseResponse(200, releaseList("v2.0.0")), nil
			}
		})}
		got := checkLatestRelease(t.Context(), client, buildinfo.Info{Version: "v1.0.0"})
		if calls != tc.calls || got.Result != "unknown" || got.RepositoryURL != "" || got.ReleaseURL != "" {
			t.Fatalf("case %+v, calls %d, result %+v", tc, calls, got)
		}
	}
}

func TestUpdateFailureDoesNotSwitchRoutes(t *testing.T) {
	for _, code := range []int{0, 403, 429, 500, 503} {
		calls := 0
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if code == 0 {
				return nil, context.DeadlineExceeded
			}
			return releaseResponse(code, ""), nil
		})}
		got := checkLatestRelease(t.Context(), client, buildinfo.Info{Version: "v1.0.0"})
		checkUpdateFailure(t, got, code == http.StatusTooManyRequests)
		if calls != 1 {
			t.Fatalf("code %d, calls %d, result %+v", code, calls, got)
		}
	}
}

func TestUpdateRespectsGitHubRateLimit(t *testing.T) {
	c := testConsole(t)
	previous := c.client
	t.Cleanup(func() { c.client = previous })
	reset := time.Now().Add(20 * time.Minute).Unix()
	var calls atomic.Int32
	c.client = &http.Client{Transport: updateTransport(func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			resp := releaseResponse(403, "")
			resp.Header.Set("X-RateLimit-Remaining", "0")
			resp.Header.Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
			return resp, nil
		}
		resp := releaseResponse(429, "")
		resp.Header.Set("Retry-After", "120")
		return resp, nil
	})}
	check := func() {
		w := httptest.NewRecorder()
		c.serveUpdateCheck(w, httptest.NewRequest(http.MethodPost, "/api/update/check", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"reason":"rate_limited"`) || !strings.Contains(w.Body.String(), `"result":"unknown"`) {
			t.Fatalf("rate-limited check: %s", w.Body.String())
		}
	}
	check()
	check()
	if calls.Load() != 1 || c.update.retryAt.Unix() != reset {
		t.Fatalf("did not honor reset: calls=%d, retry=%v", calls.Load(), c.update.retryAt)
	}
	c.update.retryAt = time.Now().Add(-time.Second)
	before := time.Now()
	check()
	check()
	if calls.Load() != 2 || c.update.retryAt.Before(before.Add(120*time.Second)) {
		t.Fatalf("did not honor Retry-After: calls=%d, retry=%v", calls.Load(), c.update.retryAt)
	}
}

func TestUpdatePaginatesAndChoosesNewestFormalVersion(t *testing.T) {
	for _, failSecond := range []bool{false, true} {
		var calls int
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != releasesAPI+"&page="+strconv.Itoa(calls) {
				t.Errorf("unexpected page URL: %s", r.URL)
			}
			if calls == 1 {
				resp := releaseResponse(200, releaseList("v1.9.0"))
				resp.Header.Set("Link", `<https://untrusted.invalid/other>; rel="next"`)
				return resp, nil
			}
			if failSecond {
				return releaseResponse(500, ""), nil
			}
			return releaseResponse(200, `[{"tag_name":"v1.10.0","html_url":"https://github.com/renamed/new-project/releases/tag/v1.10.0"},{"tag_name":"v2.0.0-beta.1","prerelease":true}]`), nil
		})}
		got := checkLatestRelease(context.Background(), client, buildinfo.Info{Version: "v1.0.0", Kind: "formal"})
		if calls != 2 || (failSecond && (got.Result != "unknown" || got.Reason != "failed" || got.RepositoryURL != "")) || (!failSecond && (got.Result != "available" || got.LatestVersion != "v1.10.0" || got.RepositoryURL != "https://github.com/renamed/new-project" || got.ReleaseURL != got.RepositoryURL+"/releases/tag/v1.10.0")) {
			t.Fatalf("failSecond=%t, calls=%d, result=%+v", failSecond, calls, got)
		}
	}
}

func TestUpdateStartupSharesCheckAndNotice(t *testing.T) {
	c := testConsole(t)
	previousVersion, previousKind, previousRevision := buildinfo.Version, buildinfo.Kind, buildinfo.SourceRevision
	buildinfo.Version, buildinfo.Kind, buildinfo.SourceRevision = "v0.9.0-beta.4", "development", strings.Repeat("a", 40)
	t.Cleanup(func() {
		buildinfo.Version, buildinfo.Kind, buildinfo.SourceRevision = previousVersion, previousKind, previousRevision
	})
	oldClient := c.client
	t.Cleanup(func() { c.client = oldClient })
	started, release := make(chan struct{}, 2), make(chan struct{})
	var calls atomic.Int32
	c.client = &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 3 {
			return releaseResponse(http.StatusServiceUnavailable, ""), nil
		}
		started <- struct{}{}
		select {
		case <-release:
			return releaseResponse(200, releaseList("v1.0.0")), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})}

	c.StartUpdateCheck()
	<-started
	c.StartUpdateCheck()
	request := func(path string, token bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://"+c.address+path, strings.NewReader("{}"))
		if token {
			r.Header.Set("X-SWD-Token", c.token)
		}
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		return w
	}
	if got := request("/api/update/notice", false); got.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated notice claim = %d", got.Code)
	}
	c.mu.Lock()
	joined := c.startUpdateCheckLocked(false)
	if joined != c.updateDone {
		c.mu.Unlock()
		t.Fatal("manual check did not join the startup check")
	}
	c.mu.Unlock()
	close(release)
	<-joined
	c.mu.Lock()
	result := c.updateSnapshotLocked()
	c.mu.Unlock()
	if result.Result != "available" || !result.StartupNotice {
		t.Fatalf("startup result = %+v", result)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("concurrent checks sent %d requests", got)
	}
	first, second := request("/api/update/notice", true), request("/api/update/notice", true)
	if !strings.Contains(first.Body.String(), "v1.0.0") || strings.Contains(second.Body.String(), "v1.0.0") {
		t.Fatalf("notice claims = %s, %s", first.Body.String(), second.Body.String())
	}
	response := request("/api/update/check", true)
	if response.Code != http.StatusOK || calls.Load() != 2 {
		t.Fatalf("manual retry = %d, calls=%d", response.Code, calls.Load())
	}
	if json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Result != "available" || result.CheckedAt == "" {
		t.Fatalf("manual result = %s", response.Body.String())
	}
	if got := request("/api/update/notice", true); strings.Contains(got.Body.String(), "v1.0.0") {
		t.Fatalf("manual check created a notice: %s", got.Body.String())
	}
	retry := request("/api/update/check", true)
	var failed updateStatus
	if json.Unmarshal(retry.Body.Bytes(), &failed) != nil || failed.Result != "unknown" ||
		failed.RepositoryURL != fixtureRepository || failed.ReleaseURL != "" || failed.LatestVersion != "" {
		t.Fatalf("failed retry should keep only the verified project link: %s", retry.Body.String())
	}
}

func TestUpdateWaitsForConsentAndCancelsOnShutdown(t *testing.T) {
	c := testConsole(t)
	oldClient := c.client
	t.Cleanup(func() { c.client = oldClient })
	started, canceled := make(chan struct{}), make(chan struct{})
	c.client = &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		close(canceled)
		return nil, r.Context().Err()
	})}
	c.mu.Lock()
	c.terms = termsReceipt{}
	c.mu.Unlock()
	c.StartUpdateCheck()
	select {
	case <-started:
		t.Fatal("checked before terms acceptance")
	default:
	}
	if err := c.acceptTerms(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("check did not start after consent")
	}
	c.BeginShutdown()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel the check")
	}
}

func TestUpdatePublicGitHub(t *testing.T) {
	if os.Getenv("SWD_UPDATE_GITHUB_LIVE") == "" {
		t.Skip("set SWD_UPDATE_GITHUB_LIVE to check the public GitHub endpoint")
	}
	c := &Console{}
	_, client, err := c.networkFor(Settings{UpstreamMode: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if transport, ok := client.Transport.(interface{ Retire() }); ok {
			transport.Retire()
		}
		client.CloseIdleConnections()
		c.dns.Close()
	}()
	ctx, cancel := context.WithTimeout(t.Context(), updateTimeout)
	defer cancel()
	result := checkLatestRelease(ctx, client, buildinfo.Info{Version: "v0.0.1", Kind: "rebuild"})
	if result.Reason == "failed" {
		t.Fatalf("GitHub request failed through the active direct transport: %+v", result)
	}
	t.Logf("public GitHub result: %s (%s) %s", result.Result, result.Reason, result.ReleaseURL)
}
