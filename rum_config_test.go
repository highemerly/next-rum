package rumcollector

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/highemerly/rum-collector/internal/config"
)

// assetPath is the copy embedded in the binary and used by local dev and the
// E2E smoke test. Production mounts the same JSON from a ConfigMap kept in the
// (private) manifest repository; this test cannot see that copy, so mirror any
// change there by hand.
const assetPath = "assets/rum-config.json"

// TestEveryServiceHasPathGroups catches the specific mistake that made the
// deployed config useless: path_groups is keyed by service *id*, not by host, so
// a key that no service maps to is silently dead and its service silently falls
// back to the "*" rules. Neither is an error the collector can report.
func TestEveryServiceHasPathGroups(t *testing.T) {
	raw, err := os.ReadFile(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Compile(raw); err != nil {
		t.Fatalf("%s does not compile: %v", assetPath, err)
	}

	var doc struct {
		Services   map[string]string `json:"services"`
		PathGroups map[string]any    `json:"path_groups"`
		Features   map[string]any    `json:"features"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	ids := make(map[string]struct{}, len(doc.Services))
	for host, id := range doc.Services {
		ids[id] = struct{}{}
		if _, ok := doc.PathGroups[id]; !ok {
			t.Errorf("service %q (%s) has no path_groups entry: every path would fall back to the \"*\" rules", id, host)
		}
	}
	for key := range doc.PathGroups {
		if key == "*" {
			continue
		}
		if _, ok := ids[key]; !ok {
			t.Errorf("path_groups key %q matches no service id: the rules are dead", key)
		}
	}
	// features is keyed by service id too; a host or a typo there leaves the
	// feature silently off.
	for key := range doc.Features {
		if _, ok := ids[key]; !ok {
			t.Errorf("features key %q matches no service id: the features are dead", key)
		}
	}
}

// TestHandonPathGroups pins how Mastodon 5.0 URLs (handon.club) are grouped.
// The web UI no longer lives under /web (that path only redirects), and the
// advanced (multi-column) UI prefixes every route with /deck. Rules are matched
// in order, so the profile sub-pages must come before "/@*/**" (status).
func TestHandonPathGroups(t *testing.T) {
	raw, err := os.ReadFile(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Compile(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"/":                                  "home",
		"/home":                              "home_tl",
		"/deck":                              "home_tl",
		"/deck/home":                         "home_tl",
		"/notifications":                     "notifications",
		"/deck/notifications/requests/1":     "notifications",
		"/public/local":                      "public_tl",
		"/conversations":                     "dm",
		"/lists/123/edit":                    "list",
		"/tags/handon":                       "tag",
		"/deck/timelines/tag/handon":         "tag",
		"/explore/tags":                      "explore",
		"/search":                            "search",
		"/publish":                           "compose",
		"/@alice":                            "profile",
		"/@alice@example.social":             "profile",
		"/@alice/with_replies":               "profile",
		"/@alice/tagged/handon":              "profile",
		"/deck/@alice/media":                 "profile",
		"/@alice/115612345678901234":         "status",
		"/@alice/115612345678901234/reblogs": "status",
		"/deck/@alice/115612345678901234":    "status",
		"/statuses/115612345678901234":       "status",
		"/bookmarks":                         "personal",
		"/about":                             "about",
		"/privacy-policy":                    "about",
		"/web/home":                          "web_ui",
		"/auth/sign_in":                      "auth",
		"/settings/profile":                  "settings",
		"/admin/dashboard":                   "admin",
		"/getting-started":                   "other",
	}
	for _, svc := range []string{"handon", "handon-dev"} {
		for path, want := range cases {
			if got := c.ResolvePathGroup(svc, path); got != want {
				t.Errorf("%s %s: got %q, want %q", svc, path, got, want)
			}
		}
	}
}
