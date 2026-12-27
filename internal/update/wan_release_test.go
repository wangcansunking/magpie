package update

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWANLatestOnly(t *testing.T) {
	const own = "v1.0.5-wan.123456abcdef"
	oldOS, oldArch, oldVersion, oldAPI, oldWeb := goos, goarch, wanCurrent, githubAPI, githubWeb
	t.Cleanup(func() { goos, goarch, wanCurrent, githubAPI, githubWeb = oldOS, oldArch, oldVersion, oldAPI, oldWeb })
	goos, goarch = "windows", "amd64"
	UseWANReleases("dev")
	if WANReleases() {
		t.Fatal("local build opted in")
	}
	UseWANReleases(own)
	if !CanSelfUpdate(own) || Released(own) || CanSelfUpdate("2.0.0") || BinaryAsset() != "magpie.exe" {
		t.Fatal("wrong update policy")
	}
	t.Setenv("MAGPIE_UPDATE_FEED", "http://127.0.0.1:1/upstream")
	t.Setenv("MAGPIE_NOTES_FEED", "http://127.0.0.1:1/upstream")
	var release ghRelease
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/wangcansunking/magpie/releases/latest":
			json.NewEncoder(w).Encode(release)
		case "/repos/wangcansunking/magpie/releases":
			json.NewEncoder(w).Encode([]ghRelease{{Tag: "windows-v1.0.6-aabbccddeeff", Prerelease: true}, release})
		case "/wangcansunking/magpie/releases/download/windows-v1.0.6-aabbccddeeff/wan-update.json":
			w.Write([]byte("{}"))
		case "/wangcansunking/magpie/releases/download/windows-v1.0.6-aabbccddeeff/wan-update.sigstore.json":
			w.Write([]byte("unverified"))
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	githubAPI, githubWeb = server.URL, server.URL
	ctx := context.Background()
	release = ghRelease{Tag: "windows-v1.0.5-123456abcdef", Page: server.URL + "/wangcansunking/magpie/releases/tag/windows-v1.0.5-123456abcdef", Body: "WAN"}
	for _, check := range []func(context.Context) (*Release, error){Latest, LatestStable, func(c context.Context) (*Release, error) { return LatestEvery(c, "zh") }} {
		rel, err := check(ctx)
		if err != nil || rel.Version != "1.0.5-wan.123456abcdef" || len(rel.Assets) != 0 {
			t.Fatalf("%+v %v", rel, err)
		}
	}
	notes, err := NotesBack(ctx, own, 10, "")
	if err != nil || len(notes) != 1 || notes[0].Notes != "WAN" {
		t.Fatalf("notes %+v %v", notes, err)
	}
	if Newer("1.0.5-wan.ffffffffffff", own) || !Newer("1.0.10-wan.000000000000", own) {
		t.Fatal("WAN version order")
	}
	release = ghRelease{Tag: "windows-main-33b293c454ef", Page: ReleasePage("1.0.4-wan.33b293c454ef")}
	if r, err := Latest(ctx); err != nil || len(r.Assets) != 0 || Newer(r.Version, own) {
		t.Fatalf("downgrade %+v %v", r, err)
	}
	tag := "windows-v1.0.6-aabbccddeeff"
	page := server.URL + "/wangcansunking/magpie/releases/tag/" + tag
	for _, bad := range []ghRelease{
		{Tag: tag, Page: page, Draft: true}, {Tag: tag, Page: page, Prerelease: true},
		{Tag: "v2.0.0", Page: page}, {Tag: tag, Page: "https://github.com/other/project/releases/tag/" + tag},
	} {
		release = bad
		if _, err := Latest(ctx); err == nil || !strings.Contains(err.Error(), "not a published") {
			t.Fatalf("invalid Latest %+v: %v", bad, err)
		}
	}
	release = ghRelease{Tag: tag, Page: page}
	if _, err := Latest(ctx); err == nil || !strings.Contains(err.Error(), "verification failed") {
		t.Fatalf("accepted bad proof: %v", err)
	}
	staged := filepath.Join(t.TempDir(), "magpie.exe")
	if err := os.WriteFile(staged, []byte("candidate"), 0600); err != nil {
		t.Fatal(err)
	}
	rel := &Release{Version: release.wanBuild(), Assets: map[string]Asset{"magpie.exe": {SHA256: fileHash(staged)}}}
	if err := CheckWANInstall(rel, staged); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if CheckWANInstall(rel, staged) == nil {
		t.Fatal("installed a modified staged file")
	}
	release.Prerelease = true
	if CheckWANInstall(rel, staged) == nil {
		t.Fatal("installed a withdrawn release")
	}
	server.Close()
	if _, err := Latest(ctx); err == nil {
		t.Fatal("failed over from unavailable GitHub")
	}
}

func TestWANManifestAndIdentity(t *testing.T) {
	const version = "1.0.6-wan.012345abcdef"
	m := wanManifest{Version: version, SHA256: attestedSums, Size: 10}
	raw, _ := json.Marshal(m)
	if a, err := wanAsset(raw, version); err != nil || a.SHA256 != m.SHA256 || a.Size != 10 {
		t.Fatal(a, err)
	}
	if _, err := wanAsset(raw, "2.0.0"); err == nil {
		t.Fatal("accepted relabeled download")
	}
	m.SHA256 = "bad"
	bad, _ := json.Marshal(m)
	if _, err := wanAsset(bad, version); err == nil {
		t.Fatal("accepted short checksum")
	}
	var doc struct {
		Attestations []struct{ Bundle json.RawMessage }
	}
	if err := json.Unmarshal(attestFixture(t), &doc); err != nil {
		t.Fatal(err)
	}
	sum, _ := hex.DecodeString(attestedSums)
	proof := doc.Attestations[0].Bundle
	if err := verifyBundle(proof, sum); err != nil {
		t.Fatal(err)
	}
	if verifyWorkflow(proof, sum, wanWorkflow) == nil {
		t.Fatal("accepted an upstream workflow as the Windows fork")
	}
}
