package runner

import (
	"testing"
	"time"
)

func TestWroteOver_UnconfirmedWriteDoesNotShortenPermanentGuard(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "7", time.Time{})
	v.wroteOver("app1", "7", now.Add(unconfirmedWriteTTL))

	if !v.outdated("app1", "7", now.Add(unconfirmedWriteTTL)) {
		t.Fatal("stale version was accepted after an unconfirmed write replaced the permanent guard")
	}
}

func TestWroteOver_ConfirmedWriteExtendsUnconfirmedGuard(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "7", now.Add(unconfirmedWriteTTL))
	v.wroteOver("app1", "7", time.Time{})

	if !v.outdated("app1", "7", now.Add(24*time.Hour)) {
		t.Fatal("confirmed write did not keep the version outdated")
	}
}

func TestWroteOver_LaterUnconfirmedWriteExtendsEarlierDeadline(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "7", now.Add(10*time.Second))
	v.wroteOver("app1", "7", now.Add(unconfirmedWriteTTL))

	if !v.outdated("app1", "7", now.Add(10*time.Second)) {
		t.Fatal("version was accepted at the earlier deadline")
	}
	if v.outdated("app1", "7", now.Add(unconfirmedWriteTTL)) {
		t.Fatal("version stayed outdated after the later deadline")
	}
}

func TestOutdated_ExpiredVersionStaysStaleWhenNewerWriteIsConfirmed(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "9", now.Add(unconfirmedWriteTTL))
	v.wroteOver("app1", "10", time.Time{})

	if !v.outdated("app1", "9", now.Add(unconfirmedWriteTTL)) {
		t.Fatal("expired version was accepted while a newer confirmed write is recorded")
	}
	if !v.outdated("app1", "9", now.Add(unconfirmedWriteTTL)) {
		t.Fatal("second read cleared the newer confirmed write and accepted the expired version")
	}
}

func TestOutdated_ExpiredNewerVersionIsAcceptedDespiteOlderConfirmedWrite(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "9", time.Time{})
	v.wroteOver("app1", "10", now.Add(unconfirmedWriteTTL))

	if v.outdated("app1", "10", now.Add(unconfirmedWriteTTL)) {
		t.Fatal("newer version stayed outdated after its own deadline because an older write was confirmed")
	}
}

func TestOutdated_ExpiredVersionStaysStaleWhenNewerVersionWasObserved(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "9", now.Add(unconfirmedWriteTTL))
	v.wroteOver("app1", "10", now.Add(time.Minute))

	if !v.outdated("app1", "9", now.Add(unconfirmedWriteTTL)) {
		t.Fatal("expired version was accepted while a newer version is still recorded")
	}
	if !v.outdated("app1", "9", now.Add(unconfirmedWriteTTL)) {
		t.Fatal("second read cleared the newer version and accepted the expired one")
	}
	if v.outdated("app1", "10", now.Add(time.Minute)) {
		t.Fatal("newer version stayed outdated after its own deadline")
	}
}

func TestOutdated_ExpiredNewerRecordHoldsOlderVersionUntilItIsRead(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "9", now.Add(10*time.Second))
	v.wroteOver("app1", "10", now.Add(10*time.Second))

	if !v.outdated("app1", "9", now.Add(10*time.Second)) {
		t.Fatal("older version was accepted while the newer record was still present")
	}
	if v.outdated("app1", "10", now.Add(10*time.Second)) {
		t.Fatal("newer version stayed outdated after its own deadline")
	}
}

func TestOutdated_OlderCacheVersionDoesNotClearNewerRecord(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "10", time.Time{})

	if !v.outdated("app1", "5", now) {
		t.Fatal("older cached version was accepted and cleared the newer record")
	}
	if !v.outdated("app1", "5", now) {
		t.Fatal("second read cleared the newer record")
	}
	if !v.outdated("app1", "10", now) {
		t.Fatal("recorded version was no longer outdated")
	}
	if v.outdated("app1", "11", now) {
		t.Fatal("version newer than every record was treated as stale")
	}
}

func TestOutdated_NewerCacheVersionClearsOlderRecords(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v writtenVersions
	v.wroteOver("app1", "9", time.Time{})

	if v.outdated("app1", "10", now) {
		t.Fatal("newer cached version stayed outdated because an older write is recorded")
	}
	if v.outdated("app1", "9", now) {
		t.Fatal("older record survived a cache read that had caught up")
	}
}
