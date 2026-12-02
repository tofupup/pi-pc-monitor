package kiosk

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
)

// alertsFile, in the data folder, holds the last alert list a Report gave, so a
// Critical Alert survives the Pi restarting while the PC can't report.
const alertsFile = "alerts.json"

// savedAlerts is the alert list, saved whenever it changes, and again with
// each Report until a save works.
type savedAlerts struct {
	path    string
	log     *slog.Logger
	list    []alert
	unsaved bool // the last save failed
}

// restoreAlerts reads the list saved in dataDir. A list that can't be read is
// lost, with a warning.
func restoreAlerts(dataDir string, log *slog.Logger) savedAlerts {
	a := savedAlerts{path: filepath.Join(dataDir, alertsFile), log: log}
	b, err := os.ReadFile(a.path)
	if errors.Is(err, fs.ErrNotExist) {
		return a
	}
	if err == nil {
		err = json.Unmarshal(b, &a.list)
	}
	if err != nil {
		a.list = nil
		log.Warn("Saved alerts could not be read", "file", a.path, "error", err)
		return a
	}
	if len(a.list) > 0 {
		a.logList("Alerts restored")
	}
	return a
}

// set replaces the list with the one in a Report.
func (a *savedAlerts) set(list []alert) {
	if slices.Equal(a.list, list) {
		if !a.unsaved {
			return
		}
	} else {
		a.list = list
		a.logList("Alerts")
	}
	err := a.save()
	switch {
	case err != nil && !a.unsaved:
		a.log.Error("Alerts could not be saved", "file", a.path, "error", err)
	case err == nil && a.unsaved:
		a.log.Info("Alerts saved again", "file", a.path)
	}
	a.unsaved = err != nil
}

// save replaces the file whole, so a crash or a power cut leaves the old list or
// the new one, and the new one once it returns.
func (a *savedAlerts) save() error {
	b, err := json.Marshal(a.list)
	if err != nil {
		return err
	}
	dir := filepath.Dir(a.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, alertsFile+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // fails harmlessly once it's renamed
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), a.path); err != nil {
		return err
	}
	// The rename is on disk only once the folder is.
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func (a *savedAlerts) logList(msg string) {
	dismissed := 0
	for _, x := range a.list {
		if x.Dismissed {
			dismissed++
		}
	}
	a.log.Info(msg, "active", len(a.list)-dismissed, "dismissed", dismissed)
}
