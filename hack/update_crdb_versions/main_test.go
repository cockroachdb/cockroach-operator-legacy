/*
Copyright 2026 The Cockroach Authors

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    https://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/cockroachdb/cockroach-operator/hack/update_crdb_versions"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

var (
	crdbURLPath = "/v2/cockroachdb/cockroach/tags/list"
)

func TestUpdateCrdbVersions(t *testing.T) {
	useReleases(t, `{"releases":[
		{"version":"v22.2.0","kind":"production","withdrawn":false},
		{"version":"v22.1.10","kind":"production","withdrawn":false},
		{"version":"v22.1.2","kind":"production","withdrawn":false},
		{"version":"v22.1.3","kind":"production","withdrawn":true},
		{"version":"v22.1.4","kind":"production","withdrawn":false},
		{"version":"v22.2.0-rc.1","kind":"testing","withdrawn":false},
		{"version":"v22.2.1","kind":"testing","withdrawn":false},
		{"version":"v1.0","kind":"production","withdrawn":false},
		{"version":"v19.2.0","kind":"production","withdrawn":false},
		{"version":"v21.1.8","kind":"production","withdrawn":false}
	]}`)

	// Only the amd64 image of v22.1.2 is wanted. v22.2.0's image isn't published, and
	// v22.3.0 isn't a release.
	redHatServer := newRedHatServer(t, `{"data":[
		{"architecture":"arm64","docker_image_digest":"sha256:image22.1.2-arm64","repositories":[{"published":true,"tags":[{"name":"v22.1.2"}]}]},
		{"architecture":"s390x","docker_image_digest":"sha256:image22.1.2-s390x","repositories":[{"published":true,"tags":[{"name":"v22.1.2"}]}]},
		{"architecture":"amd64","docker_image_digest":"sha256:image22.1.2","repositories":[{"published":true,"tags":[{"name":"v22.1.2"},{"name":"latest"}]}]},
		{"architecture":"amd64","docker_image_digest":"sha256:image22.2.0","repositories":[{"published":false,"tags":[{"name":"v22.2.0"}]}]},
		{"architecture":"amd64","docker_image_digest":"sha256:image22.3.0","repositories":[{"published":true,"tags":[{"name":"v22.3.0"}]}]}
	]}`)

	// Every release except v22.1.4 is on Docker Hub.
	pages := [][]string{
		{"v1.0", "v19.2.0", "v21.1.8", "v22.1.10", "v22.1.2"},
		{"v22.1.3", "v22.2.0", "v22.2.0-rc.1", "v22.2.1", "v22.3.0", "latest"},
	}
	var dockerServer *httptest.Server
	dockerRequests := 0
	dockerServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, crdbURLPath, r.URL.Path)
		dockerRequests++

		// Exercise retry handling without slowing down the test.
		if dockerRequests == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}

		if r.URL.Query().Get("page") == "" {
			writeDockerPage(t, w, dockerServer.URL+crdbURLPath+"?page=2", pages[0])
			return
		}
		writeDockerPage(t, w, "", pages[1])
	}))
	defer dockerServer.Close()
	useDockerRegistry(t, dockerServer)

	updated, err := GenerateCrdbVersions(redHatServer.URL, nil)
	require.NoError(t, err)
	data, err := yaml.Marshal(updated)
	require.NoError(t, err)
	// v22.1.10 comes after v22.1.2 only when sorted as versions, not as text.
	require.Equal(t, `CrdbVersions:
- image: cockroachdb/cockroach:v22.1.2
  redhatImage: registry.connect.redhat.com/cockroachdb/cockroach@sha256:image22.1.2
  tag: v22.1.2
- image: cockroachdb/cockroach:v22.1.10
  tag: v22.1.10
- image: cockroachdb/cockroach:v22.2.0
  tag: v22.2.0
`, string(data))
	require.Equal(t, 3, dockerRequests, "one retry plus two paginated requests")
}

func TestFetchReleases(t *testing.T) {
	redHatServer := newRedHatServer(t, `{"data":[]}`)
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeDockerPage(t, w, "", tagNames("v22.1.0"))
	}))
	defer dockerServer.Close()
	useDockerRegistry(t, dockerServer)

	t.Run("retries", func(t *testing.T) {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			if requests == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, releasesJSON("v22.1.0"))
		}))
		defer server.Close()
		useReleasesURL(t, server.URL)

		updated, err := GenerateCrdbVersions(redHatServer.URL, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"v22.1.0"}, versionTags(updated))
		require.Equal(t, 2, requests)
	})

	t.Run("no usable releases", func(t *testing.T) {
		useReleases(t, `{"versions":[]}`)
		_, err := GenerateCrdbVersions(redHatServer.URL, []string{"v22.1.0"})
		require.ErrorContains(t, err, "no usable CRDB releases")
	})
}

func TestUpdateCrdbVersionsFailsWhenDockerRegistryRemainsUnavailable(t *testing.T) {
	redHatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[]}`)
	}))
	defer redHatServer.Close()

	dockerRequests := 0
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dockerRequests++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer dockerServer.Close()

	useDockerRegistry(t, dockerServer)
	useReleases(t, releasesJSON("v22.1.0", "v22.2.0"))

	_, err := GenerateCrdbVersions(redHatServer.URL, nil)
	require.ErrorContains(t, err, "request failed after 6 attempts")
	require.Equal(t, 6, dockerRequests)
}

// TestFetchDockerRegistryTagsRetriesMidPagination ensures a 429 encountered after the
// first page has already been collected is retried without losing tags.
func TestFetchDockerRegistryTagsRetriesMidPagination(t *testing.T) {
	redHatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"architecture":"amd64","docker_image_digest":"sha256:image1","repositories":[{"published":true,"tags":[{"name":"v22.1.0"}]}]},
			{"architecture":"amd64","docker_image_digest":"sha256:image2","repositories":[{"published":true,"tags":[{"name":"v22.2.0"}]}]}
		]}`)
	}))
	defer redHatServer.Close()

	var dockerServer *httptest.Server
	page2Attempts := 0
	dockerServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			writeDockerPage(t, w, dockerServer.URL+crdbURLPath+"?page=2", tagNames("v22.1.0"))
			return
		}

		// The first time page two is requested, force a retry mid-pagination.
		page2Attempts++
		if page2Attempts == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		writeDockerPage(t, w, "", tagNames("v22.2.0"))
	}))
	defer dockerServer.Close()

	useDockerRegistry(t, dockerServer)
	useReleases(t, releasesJSON("v22.1.0", "v22.2.0"))

	updated, err := GenerateCrdbVersions(redHatServer.URL, nil)
	require.NoError(t, err)
	require.Equal(t, 2, page2Attempts, "page two should be retried once")
	require.Equal(t, []string{"v22.1.0", "v22.2.0"}, versionTags(updated))
}

// TestFetchDockerRegistryTagsDetectsPaginationLoop ensures a self-referential Next
// link is detected instead of looping forever.
func TestFetchDockerRegistryTagsDetectsPaginationLoop(t *testing.T) {
	redHatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[]}`)
	}))
	defer redHatServer.Close()

	var dockerServer *httptest.Server
	dockerServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Always point at the same next-page URL to create a loop.
		writeDockerPage(t, w, dockerServer.URL+crdbURLPath+"?page=stuck", tagNames("v22.1.0"))
	}))
	defer dockerServer.Close()

	useDockerRegistry(t, dockerServer)
	useReleases(t, releasesJSON("v22.1.0", "v22.2.0"))

	_, err := GenerateCrdbVersions(redHatServer.URL, nil)
	require.ErrorContains(t, err, "Docker registry pagination loop")
}

// TestUpdateVersionsFileKeepsFileOnRemoval proves the end-to-end flow leaves the
// versions file untouched when generation would drop a supported version, and
// that -allow-removals lets the removal through.
func TestUpdateVersionsFileKeepsFileOnRemoval(t *testing.T) {
	// Generation only sees v22.1.0 and v22.2.0, so v22.1.2 would be removed.
	redHatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"architecture":"amd64","docker_image_digest":"sha256:image1","repositories":[{"published":true,"tags":[{"name":"v22.1.0"}]}]},
			{"architecture":"amd64","docker_image_digest":"sha256:image2","repositories":[{"published":true,"tags":[{"name":"v22.2.0"}]}]}
		]}`)
	}))
	defer redHatServer.Close()

	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeDockerPage(t, w, "", tagNames("v22.1.0", "v22.2.0"))
	}))
	defer dockerServer.Close()

	useDockerRegistry(t, dockerServer)
	useReleases(t, releasesJSON("v22.1.0", "v22.2.0"))

	original := `#
# Supported CockroachDB versions.
#
CrdbVersions:
- image: cockroachdb/cockroach:v22.1.0
  redhatImage: registry.connect.redhat.com/cockroachdb/cockroach@sha256:image1
  tag: v22.1.0
- image: cockroachdb/cockroach:v22.1.2
  redhatImage: registry.connect.redhat.com/cockroachdb/cockroach@sha256:image1.2
  tag: v22.1.2
- image: cockroachdb/cockroach:v22.2.0
  redhatImage: registry.connect.redhat.com/cockroachdb/cockroach@sha256:image2
  tag: v22.2.0
`
	path := filepath.Join(t.TempDir(), "crdb-versions.yaml")
	require.NoError(t, os.WriteFile(path, []byte(original), 0644))

	// Without -allow-removals the run aborts and the file is left as-is.
	err := UpdateVersionsFile(path, redHatServer.URL, false)
	require.ErrorContains(t, err, "refusing to remove existing CRDB versions: v22.1.2")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, string(after), "file must be unchanged when a removal is refused")

	// With -allow-removals the removal is permitted and the file is rewritten.
	require.NoError(t, UpdateVersionsFile(path, redHatServer.URL, true))
	rewritten, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(rewritten), "tag: v22.1.2")
	require.Contains(t, string(rewritten), "tag: v22.1.0\n")
	require.Contains(t, string(rewritten), "tag: v22.2.0\n")
}

// TestUpdateVersionsFileKeepsListedVersions covers listed versions that were withdrawn
// or aren't in the release list.
func TestUpdateVersionsFileKeepsListedVersions(t *testing.T) {
	useReleases(t, `{"releases":[
		{"version":"v22.1.0","kind":"production","withdrawn":true},
		{"version":"v22.2.0","kind":"production","withdrawn":false}
	]}`)
	redHatServer := newRedHatServer(t, `{"data":[
		{"architecture":"amd64","docker_image_digest":"sha256:image1","repositories":[{"published":true,"tags":[{"name":"v22.1.0"}]}]},
		{"architecture":"amd64","docker_image_digest":"sha256:image2","repositories":[{"published":true,"tags":[{"name":"v22.1.1"}]}]}
	]}`)
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeDockerPage(t, w, "", tagNames("v22.1.0", "v22.1.1", "v22.2.0"))
	}))
	defer dockerServer.Close()
	useDockerRegistry(t, dockerServer)

	path := filepath.Join(t.TempDir(), "crdb-versions.yaml")
	listed := `CrdbVersions:
- image: cockroachdb/cockroach:v22.1.0
  redhatImage: registry.connect.redhat.com/cockroachdb/cockroach@sha256:image1
  tag: v22.1.0
- image: cockroachdb/cockroach:v22.1.1
  redhatImage: registry.connect.redhat.com/cockroachdb/cockroach@sha256:image2
  tag: v22.1.1
`
	require.NoError(t, os.WriteFile(path, []byte(listed), 0644))
	require.NoError(t, UpdateVersionsFile(path, redHatServer.URL, false))

	written, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(written), listed+`- image: cockroachdb/cockroach:v22.2.0
  tag: v22.2.0
`)
}

// TestUpdateVersionsFileKeepsRedHatImages checks that a version can't lose its Red Hat
// image unnoticed.
func TestUpdateVersionsFileKeepsRedHatImages(t *testing.T) {
	redHatServer := newRedHatServer(t, `{"data":[]}`)
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeDockerPage(t, w, "", tagNames("v22.1.0", "v22.2.0"))
	}))
	defer dockerServer.Close()
	useDockerRegistry(t, dockerServer)
	useReleases(t, releasesJSON("v22.1.0", "v22.2.0"))

	path := filepath.Join(t.TempDir(), "crdb-versions.yaml")
	original := `CrdbVersions:
- image: cockroachdb/cockroach:v22.1.0
  redhatImage: registry.connect.redhat.com/cockroachdb/cockroach@sha256:image1
  tag: v22.1.0
- image: cockroachdb/cockroach:v22.2.0
  tag: v22.2.0
`
	require.NoError(t, os.WriteFile(path, []byte(original), 0644))

	err := UpdateVersionsFile(path, redHatServer.URL, false)
	require.ErrorContains(t, err, "refusing to remove the Red Hat images of existing CRDB versions: v22.1.0;")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, string(after))

	require.NoError(t, UpdateVersionsFile(path, redHatServer.URL, true))
	after, err = os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(after), "redhatImage:")
	require.Contains(t, string(after), "tag: v22.1.0\n")
}

// TestUpdateVersionsFileBootstrapsMissingFile ensures a missing versions file is
// treated as an empty baseline rather than a fatal error.
func TestUpdateVersionsFileBootstrapsMissingFile(t *testing.T) {
	redHatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"architecture":"amd64","docker_image_digest":"sha256:image1","repositories":[{"published":true,"tags":[{"name":"v22.1.0"}]}]}
		]}`)
	}))
	defer redHatServer.Close()

	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeDockerPage(t, w, "", tagNames("v22.1.0"))
	}))
	defer dockerServer.Close()

	useDockerRegistry(t, dockerServer)
	useReleases(t, releasesJSON("v22.1.0", "v22.2.0"))

	path := filepath.Join(t.TempDir(), "crdb-versions.yaml")
	require.NoError(t, UpdateVersionsFile(path, redHatServer.URL, false))

	written, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(written), "tag: v22.1.0\n")
}

// The Hub API rejects anonymous page 11 even for a public repository. The
// Registry API must authenticate and follow its cursor beyond the first 1000 tags.
func TestFetchDockerRegistryTagsBeyondAnonymousHubLimit(t *testing.T) {
	redHatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"architecture":"amd64","docker_image_digest":"sha256:image1","repositories":[{"published":true,"tags":[{"name":"v22.1.0"}]}]},
			{"architecture":"amd64","docker_image_digest":"sha256:image2","repositories":[{"published":true,"tags":[{"name":"v22.2.0"}]}]}
		]}`)
	}))
	defer redHatServer.Close()

	requests := 0
	dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		require.Equal(t, "Bearer public-read-token", r.Header.Get("Authorization"))
		require.Equal(t, "1000", r.URL.Query().Get("n"))
		if r.URL.Query().Get("last") == "" {
			names := []string{"v22.1.0"}
			for i := range 999 {
				names = append(names, fmt.Sprintf("build-%d", i))
			}
			writeDockerPage(t, w, crdbURLPath+"?n=1000&last=build-998", names)
			return
		}
		require.Equal(t, "build-998", r.URL.Query().Get("last"))
		writeDockerPage(t, w, "", tagNames("v22.2.0"))
	}))
	defer dockerServer.Close()
	useDockerRegistry(t, dockerServer)
	useReleases(t, releasesJSON("v22.1.0", "v22.2.0"))

	updated, err := GenerateCrdbVersions(redHatServer.URL, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"v22.1.0", "v22.2.0"}, versionTags(updated))
	require.Equal(t, 2, requests)
}

func TestFetchDockerRegistryTagsRejectsInvalidPagination(t *testing.T) {
	for _, link := range []string{
		`invalid`,
		`<https://example.com/tags>; rel="next"`,
		`</another-repository/tags/list>; rel="next"`,
	} {
		t.Run(link, func(t *testing.T) {
			redHatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `{"data":[]}`)
			}))
			defer redHatServer.Close()
			dockerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Link", link)
				fmt.Fprint(w, `{"tags":["v22.1.0"]}`)
			}))
			defer dockerServer.Close()
			useDockerRegistry(t, dockerServer)
			useReleases(t, releasesJSON("v22.1.0", "v22.2.0"))

			_, err := GenerateCrdbVersions(redHatServer.URL, nil)
			require.ErrorContains(t, err, "pagination link")
		})
	}
}

func TestFetchDockerRegistryTokenFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"denied", http.StatusForbidden, `{}`, "fetching Docker registry token"},
		{"empty", http.StatusOK, `{"token":""}`, "empty token"},
		{"invalid", http.StatusOK, `{`, "decoding Docker registry token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			redHatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `{"data":[]}`)
			}))
			defer redHatServer.Close()
			tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer tokenServer.Close()
			previous := DockerRegistryTokenURL
			DockerRegistryTokenURL = tokenServer.URL
			useReleases(t, releasesJSON("v22.1.0"))
			t.Cleanup(func() { DockerRegistryTokenURL = previous })

			_, err := GenerateCrdbVersions(redHatServer.URL, nil)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestValidateNoVersionRemovals(t *testing.T) {
	existing := []string{"v25.2.2", "v26.2.4"}

	require.NoError(t, ValidateNoVersionRemovals(existing,
		[]string{"v25.2.2", "v26.2.4", "v26.2.5"}))

	err := ValidateNoVersionRemovals(existing, []string{"v26.2.4"})
	require.EqualError(t, err,
		"refusing to remove existing CRDB versions: v25.2.2; rerun with CRDB_VERSION_UPDATE_ARGS=-allow-removals for an intentional removal")
}

// newRedHatServer serves body as the Red Hat catalog's response.
func newRedHatServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

// useReleases serves body as the CockroachDB release list.
func useReleases(t *testing.T, body string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	useReleasesURL(t, server.URL)
}

func useReleasesURL(t *testing.T, url string) {
	t.Helper()
	previous := ReleasesURL
	ReleasesURL = url
	t.Cleanup(func() { ReleasesURL = previous })
}

// releasesJSON lists the versions as production releases.
func releasesJSON(versions ...string) string {
	entries := make([]string, 0, len(versions))
	for _, v := range versions {
		entries = append(entries, fmt.Sprintf(`{"version":%q,"kind":"production","withdrawn":false}`, v))
	}
	return `{"releases":[` + strings.Join(entries, ",") + `]}`
}

// useDockerRegistry supplies anonymous pull tokens without account credentials.
func useDockerRegistry(t *testing.T, registry *httptest.Server) {
	t.Helper()
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Empty(t, r.Header.Get("Authorization"))
		require.Equal(t, "registry.docker.io", r.URL.Query().Get("service"))
		require.Equal(t, "repository:cockroachdb/cockroach:pull", r.URL.Query().Get("scope"))
		fmt.Fprint(w, `{"token":"public-read-token"}`)
	}))
	t.Cleanup(tokenServer.Close)
	previousTags, previousToken := DockerRegistryTagsURL, DockerRegistryTokenURL
	DockerRegistryTagsURL = registry.URL + crdbURLPath
	DockerRegistryTokenURL = tokenServer.URL + "?service=registry.docker.io&scope=repository:cockroachdb/cockroach:pull"
	t.Cleanup(func() { DockerRegistryTagsURL, DockerRegistryTokenURL = previousTags, previousToken })
}

// writeDockerPage encodes a Registry API page and its optional next-page link.
func writeDockerPage(t *testing.T, w http.ResponseWriter, next string, names []string) {
	t.Helper()
	if next != "" {
		w.Header().Set("Link", fmt.Sprintf(`<%s>; rel="next"`, next))
	}
	require.NoError(t, json.NewEncoder(w).Encode(struct {
		Name string   `json:"name"`
		Tags []string `json:"tags"`
	}{Name: "cockroachdb/cockroach", Tags: names}))
}

func tagNames(names ...string) []string {
	return names
}

// versionTags marshals generated versions and extracts just the tags in order.
func versionTags(updated any) []string {
	data, err := yaml.Marshal(updated)
	if err != nil {
		panic(err)
	}
	var out struct {
		CrdbVersions []struct {
			Tag string `yaml:"tag"`
		} `yaml:"CrdbVersions"`
	}
	if err := yaml.Unmarshal(data, &out); err != nil {
		panic(err)
	}
	tags := make([]string, 0, len(out.CrdbVersions))
	for _, v := range out.CrdbVersions {
		tags = append(tags, v.Tag)
	}
	return tags
}
