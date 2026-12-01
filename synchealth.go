package main

// Sync health: every syncOnce records whether it worked, so a broken sync is
// loud instead of a log line nobody reads (2026-11-30: a trigger bug failed
// every sync for two days; reviews never reached the database and mining kept
// picking words he already knew).
//
//   meta sync_error        last error ('' = healthy)
//   meta sync_error_since  RFC3339 time of the first failure in this run of failures
//   meta sync_fails        consecutive failures
//   meta sync_ok_at        last successful sync
//
// "AnkiConnect unreachable" (Anki closed) is NOT a failure: it's recorded as
// anki_closed and shown greyed out, never alerted.
// Surfaces: a red banner on every harness tab (/api/status sync_health), a
// desktop notification from `mdb serve` (2nd failure in a row, then hourly,
// plus one when it recovers), and `mdb sync` prints SYNC FAILING on stderr.

import (
	"database/sql"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type syncHealth struct {
	Failing    bool   `json:"failing"`
	Error      string `json:"error,omitempty"`
	Since      string `json:"since,omitempty"`
	Fails      int    `json:"fails"`
	OkAt       string `json:"ok_at,omitempty"`
	AnkiClosed bool   `json:"anki_closed"`
}

func syncOnce(db *sql.DB, days int, full bool) (syncStats, error) {
	st, err := syncOnceRaw(db, days, full)
	recordSyncResult(db, err)
	return st, err
}

func recordSyncResult(db *sql.DB, err error) {
	now := time.Now().Format(time.RFC3339)
	switch {
	case err == nil:
		setMeta(db, "sync_error", "")
		setMeta(db, "sync_error_since", "")
		setMeta(db, "sync_fails", "0")
		setMeta(db, "sync_anki_closed", "")
		setMeta(db, "sync_ok_at", now)
	case strings.Contains(err.Error(), "AnkiConnect unreachable"):
		setMeta(db, "sync_anki_closed", now)
	default:
		n, _ := strconv.Atoi(getMeta(db, "sync_fails"))
		if n == 0 {
			setMeta(db, "sync_error_since", now)
		}
		setMeta(db, "sync_fails", strconv.Itoa(n+1))
		setMeta(db, "sync_error", err.Error())
		setMeta(db, "sync_anki_closed", "")
	}
}

func getSyncHealth(db *sql.DB) syncHealth {
	n, _ := strconv.Atoi(getMeta(db, "sync_fails"))
	return syncHealth{
		Failing:    n > 0,
		Error:      getMeta(db, "sync_error"),
		Since:      getMeta(db, "sync_error_since"),
		Fails:      n,
		OkAt:       getMeta(db, "sync_ok_at"),
		AnkiClosed: getMeta(db, "sync_anki_closed") != "",
	}
}

var (
	alertedAt   time.Time
	alertActive bool
)

// alertSyncHealth runs after each sync in the serve loop.
func alertSyncHealth(db *sql.DB) {
	h := getSyncHealth(db)
	switch {
	case h.Fails >= 2 && (!alertActive || time.Since(alertedAt) >= time.Hour):
		desktopNotify("Fazon-DB sync is FAILING",
			fmt.Sprintf("%d syncs in a row since %s.\n%s\nReviews aren't reaching the database: known words and mining are stale. Details: http://127.0.0.1:8790",
				h.Fails, shortTime(h.Since), h.Error), true)
		alertActive, alertedAt = true, time.Now()
	case !h.Failing && alertActive:
		desktopNotify("Fazon-DB sync recovered", "Anki sync is working again.", false)
		alertActive = false
	}
}

func shortTime(rfc string) string {
	t, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		return rfc
	}
	return t.Format("Jan 2 15:04")
}

// desktopNotify goes straight to org.freedesktop.Notifications (no notify-send
// on this machine). critical = urgency 2, which Plasma keeps on screen.
func desktopNotify(summary, body string, critical bool) {
	urg := "1"
	if critical {
		urg = "2"
	}
	cmd := exec.Command("gdbus", "call", "--session",
		"--dest", "org.freedesktop.Notifications",
		"--object-path", "/org/freedesktop/Notifications",
		"--method", "org.freedesktop.Notifications.Notify",
		"Fazon-DB", "0", "dialog-error", summary, body, "[]",
		"{'urgency': <byte "+urg+">}", "0")
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Printf("notify: %v: %s", err, out)
	}
}
