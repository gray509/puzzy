package wordle

import (
	"strings"
	"testing"
	"time"
)

func TestPracticeRoundTrip(t *testing.T) {
	const secret = "test-secret"
	const uid = "11111111-1111-1111-1111-111111111111"
	now := time.Unix(1700000000, 0)

	id := SignPractice(secret, 42, uid, now)
	pos, ok := ParsePractice(secret, id, uid, now.Add(time.Hour))
	if !ok || pos != 42 {
		t.Fatalf("round trip: pos=%d ok=%v", pos, ok)
	}
	if !strings.HasPrefix(id, "wordle:practice:42:") {
		t.Errorf("id format = %q", id)
	}
}

func TestPracticeRejections(t *testing.T) {
	const secret = "test-secret"
	const uid = "11111111-1111-1111-1111-111111111111"
	const other = "22222222-2222-2222-2222-222222222222"
	now := time.Unix(1700000000, 0)
	id := SignPractice(secret, 7, uid, now)

	tests := []struct {
		name   string
		secret string
		id     string
		user   string
		at     time.Time
	}{
		{"forged signature", secret, "wordle:practice:7:1700000000:0000000000000000", uid, now},
		{"tampered position", secret, strings.Replace(id, ":7:", ":8:", 1), uid, now},
		{"cross-user", secret, id, other, now},
		{"wrong key", "other-secret", id, uid, now},
		{"expired", secret, id, uid, now.Add(8 * 24 * time.Hour)},
		{"garbage", secret, "not-an-id", uid, now},
		{"daily id passed as practice", secret, "wordle:2026-12-22", uid, now},
	}
	for _, tt := range tests {
		if _, ok := ParsePractice(tt.secret, tt.id, tt.user, tt.at); ok {
			t.Errorf("%s: ParsePractice accepted the id", tt.name)
		}
	}

	// The 7-day boundary itself: exactly at the TTL the id is still good
	// (expiry is > TTL, not >=).
	if _, ok := ParsePractice(secret, id, uid, now.Add(7*24*time.Hour)); !ok {
		t.Error("id rejected exactly at the TTL boundary")
	}
}
