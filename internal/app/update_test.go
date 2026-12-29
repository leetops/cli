package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/leetops/cli/internal/i18n"
	"github.com/leetops/cli/internal/store"
	"github.com/leetops/cli/internal/ui"
	"github.com/leetops/cli/internal/update"
)

func TestNotice(t *testing.T) {
	files := `[{"tag_name":"v9.0.0","assets":[{"name":"provenance.sigstore.json","browser_download_url":"x"}`
	for _, system := range []string{"linux_amd64.tar.gz", "linux_arm64.tar.gz", "darwin_amd64.tar.gz", "darwin_arm64.tar.gz", "windows_amd64.zip", "windows_arm64.zip"} {
		files += `,{"name":"leetops_9.0.0_` + system + `","browser_download_url":"x"}`
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write([]byte(files + "]}]"))
	}))
	defer server.Close()
	texts, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEETOPS_NO_UPDATE_CHECK", "")
	var out bytes.Buffer
	a := &App{
		ui: &ui.UI{Out: &out, Interactive: true}, texts: texts, store: &store.Store{Dir: t.TempDir()},
		releases: &update.Source{Address: server.URL, Client: server.Client()},
	}
	tell := func(want bool, requested int) {
		t.Helper()
		out.Reset()
		a.notice(t.Context())()
		if got := strings.Contains(out.String(), "LeetOps 9.0.0 is available. Get it with leetops update"); got != want || requests != requested {
			t.Errorf("got %q after %d requests, want %d", out.String(), requests, requested)
		}
	}
	tell(true, 1)
	tell(true, 1) // the same day
	if err := a.store.SaveUpdateCheck(store.UpdateCheck{CheckedAt: time.Now().Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	tell(true, 2)

	a.ui.Interactive = false
	tell(false, 2)
	a.ui.Interactive = true
	t.Setenv("LEETOPS_NO_UPDATE_CHECK", "1")
	tell(false, 2)

	// Without internet, the player only notices that there is no notice.
	t.Setenv("LEETOPS_NO_UPDATE_CHECK", "")
	server.Close()
	a.store = &store.Store{Dir: t.TempDir()}
	tell(false, 2)
}

func TestUpdateWithoutReleases(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) }))
	p := newPlayer(t)
	p.releases = &update.Source{Address: server.URL, Client: server.Client()}
	p.expect(0, "is the latest version", "", "update")
	server.Close()
	p.expect(1, "internet connection", "", "update")
}
