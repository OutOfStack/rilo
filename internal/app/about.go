package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"
)

const (
	repositoryURL = "https://github.com/OutOfStack/rilo"
	devVersion    = "0.0.0"
)

var (
	// version is set by the Makefile, which gets it from the release tag.
	version = devVersion
	// latestReleaseURL leaves out drafts and prereleases.
	latestReleaseURL = "https://api.github.com/repos/OutOfStack/rilo/releases/latest"

	errUpdateCheck = errors.New("cannot check for updates")
)

// Version returns the version of this build, or nothing for a development build.
func (a *App) Version() string {
	if version == devVersion {
		return ""
	}
	return version
}

// CheckUpdate returns the latest released version if it is newer than this build.
func (a *App) CheckUpdate(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errUpdateCheck, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: GitHub answered %s", errUpdateCheck, resp.Status)
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err = json.UnmarshalRead(io.LimitReader(resp.Body, 1<<20), &release); err != nil {
		return "", fmt.Errorf("%w: %w", errUpdateCheck, err)
	}
	latest, err := parseVersion(release.Tag)
	if err != nil {
		return "", err
	}
	current, err := parseVersion("v" + version)
	if err != nil || slices.Compare(latest[:], current[:]) <= 0 {
		return "", err
	}
	return release.Tag[1:], nil
}

// The release workflow accepts only tags such as v0.1.0.
func parseVersion(tag string) (v [3]int, err error) {
	if _, err = fmt.Sscanf(tag+"\n", "v%d.%d.%d\n", &v[0], &v[1], &v[2]); err != nil {
		return v, fmt.Errorf("%w: unknown version %q", errUpdateCheck, tag)
	}
	return v, nil
}

// OpenRepository opens the source code page in the default browser.
func (a *App) OpenRepository() error {
	return a.dialogs.openURL(repositoryURL)
}

// OpenDownload opens the page of the latest release in the default browser.
func (a *App) OpenDownload() error {
	return a.dialogs.openURL(repositoryURL + "/releases/latest")
}

// ShowLicenses reveals the third-party notices, which are next to Rilo's own license.
func (a *App) ShowLicenses() error {
	return revealBundled("THIRD-PARTY-NOTICES.txt")
}
