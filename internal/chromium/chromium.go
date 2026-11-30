// Package chromium starts the headless Chromium that shows the Kiosk's page to
// tests and scripts.
package chromium

import (
	"context"
	"os"
	"path/filepath"

	"github.com/chromedp/chromedp"
)

// UseSharedTemp puts the browser's profiles where a snap's Chromium and this
// process both see them. The snap has a /tmp of its own, so a profile there would
// be left behind: chromedp removes it from the /tmp it sees.
func UseSharedTemp() {
	if home, err := os.UserHomeDir(); err == nil {
		shared := filepath.Join(home, "snap/chromium/common")
		if _, err := os.Stat(shared); err == nil {
			os.Setenv("TMPDIR", shared)
		}
	}
}

// New is a browser, started by the first chromedp call on its context.
func New(ctx context.Context) (context.Context, context.CancelFunc) {
	// Only this repo's own page is loaded, and the sandbox is unavailable in
	// many containers and CI runners.
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.NoSandbox)
	ctx, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	ctx, cancelTab := chromedp.NewContext(ctx)
	return ctx, func() {
		cancelTab()
		cancelAlloc()
	}
}
