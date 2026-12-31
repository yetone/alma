package app

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"

	"github.com/egoist/mygo"

	"github.com/yetone/alma/desktop-native/internal/nupdate"
)

// The updater UI (settings_about.go, chatview_updater.go) runs on this
// adapter. A packaged native build (cmd/almapack writes app-update.yml
// into its resources) updates from its own electron-builder style feed
// through internal/nupdate; any other build keeps mygo.Updater, which it
// used before (disabled in development). See PACKAGING.md.

// pkgUpdate is an update either updater found.
type pkgUpdate struct {
	Version string
	Notes   string

	native *nupdate.Update
	mg     *mygo.Update

	k2Install func(context.Context, func(done, total int64)) error // k2_update_host_test.go's stand-in
}

// Install downloads, verifies and stages the update.
func (p *pkgUpdate) Install(ctx context.Context, progress func(done, total int64)) error {
	switch {
	case p.k2Install != nil:
		return p.k2Install(ctx, progress)
	case p.native != nil:
		if err := p.native.Install(ctx, progress); err != nil {
			return err
		}
		ge1WatchQuit() // ge1_update_onquit.go: install on quit
		return nil
	case p.mg != nil:
		return p.mg.Install(ctx, progress)
	}
	return errors.New("no update to install")
}

var (
	pkgOnce   sync.Once
	pkgNative *nupdate.Updater // nil: not a packaged native build
)

func pkgNativeUpdater() *nupdate.Updater {
	if pixUpdMode.Load() {
		return pixNativeUpdater()
	}
	pkgOnce.Do(func() {
		res, err := mygo.App.Path(mygo.PathResources)
		if err != nil {
			return
		}
		exe, _ := os.Executable()
		c, err := nupdate.Load(res, exe, mygo.App.Version())
		if err != nil {
			if !errors.Is(err, nupdate.ErrNotPackaged) {
				log.Printf("updater: %v", err)
			}
			return
		}
		if r := c.DisabledReason(); r != "" {
			log.Printf("updater: %s cannot update itself: %s", c.Target, r)
		}
		pkgNative = c3NewUpdater(c) // c3_updater.go: proxy, differential cache
		go pkgNative.CleanLeftovers() // earlier updates' folders (Discord: tom)
	})
	return pkgNative
}

// pkgUpdatesEnabled is mygo.Updater.Enabled for whichever updater runs.
func pkgUpdatesEnabled() bool {
	if pixUpdMode.Load() {
		u := pixNativeUpdater()
		return u != nil && u.Config.Enabled()
	}
	if u := pkgNativeUpdater(); u != nil {
		return u.Config.Enabled()
	}
	return mygo.Updater.Enabled()
}

// pkgCheck is mygo.Updater.Check for whichever updater runs: nil, nil when
// up to date, mygo.ErrUpdatesDisabled when this build cannot update.
func pkgCheck(ctx context.Context) (*pkgUpdate, error) {
	if pixUpdMode.Load() {
		return pixCheck(ctx)
	}
	if u := pkgNativeUpdater(); u != nil {
		if !u.Config.Enabled() {
			return nil, mygo.ErrUpdatesDisabled
		}
		up, err := u.Check(ctx)
		if errors.Is(err, nupdate.ErrNoUpdate) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &pkgUpdate{Version: up.Version, Notes: up.Notes, native: up}, nil
	}
	up, err := mygo.Updater.Check(ctx)
	if err != nil || up == nil {
		return nil, err
	}
	return &pkgUpdate{Version: up.Version, Notes: up.Notes, mg: up}, nil
}

// pkgRelaunch is "Restart to update". The native updater's helper swaps
// the new app in once this process exits and opens it when asked to, so
// the app quits rather than calling mygo.App.Relaunch, which would open
// the old bundle again first.
func pkgRelaunch() {
	lcNoteQuit("update-install", nil) // quitAndInstall
	a2AnnounceSilentInstall()         // a2_update.go: Windows toast, 400ms
	if u := pkgNativeUpdater(); u != nil && u.Staged() {
		if err := u.MarkRelaunch(); err != nil {
			log.Printf("updater: %v", err)
		}
		mygo.App.Quit()
		return
	}
	mygo.App.Relaunch()
}
