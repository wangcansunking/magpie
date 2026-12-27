package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/lazyre"
)

const wanRepo = "wangcansunking/magpie"

// Set once at startup. Released stays false for WAN versions, so peers
// cannot install an upstream build through the signed push protocol.
var wanCurrent string
var wanVersion = lazyre.New(`^v?(1\.0\.[1-9][0-9]{0,4})-wan\.([0-9a-f]{12})$`)
var wanTag = lazyre.New(`^windows-v(1\.0\.[1-9][0-9]{0,4})-([0-9a-f]{12})$`)

// UseWANReleases selects the fork before starting the GUI or CLI.
func UseWANReleases(v string) {
	if goos == "windows" && goarch == "amd64" && wanVersion.MatchString(v) {
		wanCurrent = strings.TrimPrefix(v, "v")
	}
}

// WANReleases reports whether updates are pinned to the Windows fork.
func WANReleases() bool { return wanCurrent != "" }

// CanSelfUpdate admits WAN builds only when the entire process uses the
// fork feed. Remote asks and pushes still use Released.
func CanSelfUpdate(v string) bool {
	if WANReleases() {
		return strings.TrimPrefix(v, "v") == wanCurrent
	}
	return Released(v)
}

func (r ghRelease) wanBuild() string {
	if r.Draft || r.Prerelease {
		return ""
	}
	// Last manually installed version. Never an install candidate.
	if r.Tag == "windows-main-33b293c454ef" {
		return "1.0.4-wan.33b293c454ef"
	}
	if m := wanTag.FindStringSubmatch(r.Tag); m != nil {
		return m[1] + "-wan." + m[2]
	}
	return ""
}

func wanPage(number, commit string) string {
	tag := "windows-v" + number + "-" + commit
	if number == "1.0.4" && commit == "33b293c454ef" {
		tag = "windows-main-" + commit
	}
	return githubWeb + "/" + wanRepo + "/releases/tag/" + tag
}

var wanWorkflow = workflowIdentity{
	SAN:    "^" + regexp.QuoteMeta("https://github.com/"+wanRepo+"/.github/workflows/windows-fork.yml@refs/heads/main") + "$",
	Issuer: "https://token.actions.githubusercontent.com",
	Repo:   "https://github.com/" + wanRepo,
}

// Read Latest directly from GitHub. A mirror, alternate feed or channel
// must not be able to nominate a prerelease, even an authentic one.
func wanRead(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("WAN release at %s: %s", address, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxSmall+1))
	if len(b) > maxSmall {
		return nil, errors.New("WAN release metadata too large")
	}
	return b, err
}

type wanManifest struct {
	Version string
	SHA256  string
	Size    int64
}

// The signed manifest binds the exact application version to magpie.exe.
// Asset URLs are derived from the tag, never taken from the manifest.
func latestWAN(ctx context.Context, lang string) (*Release, error) {
	rel, tag, err := wanHead(ctx, lang)
	if err != nil || !Newer(rel.Version, wanCurrent) {
		return rel, err
	}
	if tag == "windows-main-33b293c454ef" {
		return nil, errors.New("WAN 1.0.4 requires manual installation")
	}
	base := githubWeb + "/" + wanRepo + "/releases/download/" + tag + "/"
	return verifiedWAN(ctx, rel, base)
}

// CheckWANInstall rechecks Latest after staging. The user may leave an
// update waiting for days or withdraw it in GitHub before the app quits.
func CheckWANInstall(rel *Release, path string) error {
	if !WANReleases() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	head, _, err := wanHead(ctx, "")
	if err != nil {
		return err
	}
	if rel == nil || head.Version != rel.Version || !Newer(head.Version, wanCurrent) {
		return errors.New("the staged WAN update is no longer Latest")
	}
	if a := rel.Assets["magpie.exe"]; a.SHA256 == "" || fileHash(path) != a.SHA256 {
		return errors.New("the staged WAN executable no longer matches its verified manifest")
	}
	return nil
}

func wanHead(ctx context.Context, lang string) (*Release, string, error) {
	b, err := wanRead(ctx, Feed())
	if err != nil {
		return nil, "", err
	}
	var r ghRelease
	if err = json.Unmarshal(b, &r); err != nil {
		return nil, "", err
	}
	version := r.wanBuild()
	if version == "" || r.Page != ReleasePage(version) {
		return nil, "", errors.New("GitHub Latest is not a published Windows WAN release of " + wanRepo)
	}
	rel := &Release{Version: version, URL: r.Page, Notes: InLang(r.Body, lang)}
	return rel, r.Tag, nil
}

func verifiedWAN(ctx context.Context, rel *Release, base string) (*Release, error) {
	raw, err := wanRead(ctx, base+"wan-update.json")
	if err != nil {
		return nil, err
	}
	proof, err := wanRead(ctx, base+"wan-update.sigstore.json")
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	if err = verifyWorkflow(proof, sum[:], wanWorkflow); err != nil {
		return nil, fmt.Errorf("WAN release verification failed: %w", err)
	}
	asset, err := wanAsset(raw, rel.Version)
	if err != nil {
		return nil, err
	}
	asset.URL = base + "magpie.exe"
	rel.Assets = map[string]Asset{"magpie.exe": asset}
	return rel, nil
}

func wanAsset(raw []byte, version string) (Asset, error) {
	var m wanManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Asset{}, err
	}
	sum, err := hex.DecodeString(m.SHA256)
	if err != nil || len(sum) != sha256.Size || m.Version != version || m.Size <= 0 {
		return Asset{}, errors.New("WAN manifest does not match the release")
	}
	return Asset{Size: m.Size, SHA256: strings.ToLower(m.SHA256)}, nil
}
