package handler

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"

	"authway/apps/central/api/pkg/sessiongrant"
)

func TestDeviceOf(t *testing.T) {
	for said, want := range map[string]Device{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36":                            {"Chrome", "Windows"},
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0":              {"Edge", "Windows"},
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15":                      {"Safari", "macOS"},
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/140.0.0.0 Mobile/15E148 Safari/604.1": {"Chrome", "iPhone"},
		"Mozilla/5.0 (Linux; Android 15; SM-S921N) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/27.0 Chrome/125.0.0.0 Mobile Safari/537.36": {"Samsung Internet", "Android"},
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":                                                                     {"Firefox", "Linux"},
		"curl/8.0": {},
		"":         {},
	} {
		if got := deviceOf(said); got != want {
			t.Errorf("%q is %+v, want %+v", said, got, want)
		}
	}
}

type grantsOfOne []sessiongrant.Grant

func (g grantsOfOne) Of(context.Context, string) ([]sessiongrant.Grant, error) { return g, nil }

// Two sessions of one browser are one entry with the later sign-in; a session
// nothing is kept of is still shown.
func TestSignedInDevices_AreBrowsersAndNotSessions(t *testing.T) {
	sessions := NewAuthenticationStore(newTestRedisClient(t))
	at := time.Now().Add(-time.Hour).Truncate(time.Second).UTC()
	for session, after := range map[string]time.Duration{"s-1": 0, "s-2": time.Minute, "s-3": 2 * time.Minute} {
		sessions.Record(session, "person", Authentication{At: at.Add(after)})
		if err := sessions.RecordDevice(session, Device{Browser: "Chrome", System: "Windows"}); err != nil {
			t.Fatal(err)
		}
	}
	grants := grantsOfOne{
		{ConsentID: "c-1", SessionID: "s-1", BrowserID: "b-1"},
		{ConsentID: "c-2", SessionID: "s-2", BrowserID: "b-1"},
		{ConsentID: "c-3", SessionID: "s-2", BrowserID: "b-1"},
		{ConsentID: "c-4", SessionID: "s-3", BrowserID: "b-2"},
		{ConsentID: "c-5", SessionID: "s-4"},
	}
	got, err := NewSignedInDevicesHandler(nil, nil, grants, sessions, zap.NewNop()).of(context.Background(), "person", "s-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d entries, want 3: %+v", len(got), got)
	}
	if !got[0].Current || got[0].Browser != "Chrome" || !got[0].SignedInAt.Equal(at.Add(time.Minute)) {
		t.Errorf("first %+v, want this browser with its later sign-in", got[0])
	}
	if got[1].Current || !got[1].SignedInAt.Equal(at.Add(2*time.Minute)) {
		t.Errorf("second %+v, want the other browser", got[1])
	}
	if got[2].Current || got[2].SignedInAt != nil || got[2].Device != (Device{}) {
		t.Errorf("third %+v, want the one nothing is known of", got[2])
	}
}
