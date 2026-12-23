package wordle

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Practice challenge IDs are stateless and signed (WORDLE_SPEC §5.1):
//
//	"wordle:practice:<pos>:<issued>:<hmac16>"
//
// The HMAC covers the position, the user, and the issue time — so a
// challenge is user-bound (nobody else can play it), tamper-proof (a
// modified position fails the check), and expirable without any DB row:
// the TTL below is verified against <issued>, which is inside the signed
// payload. An abandoned practice game therefore leaves zero rows.

// PracticeTTL is how long an issued practice challenge ID remains
// playable (WORDLE_SPEC §5.1).
const PracticeTTL = 7 * 24 * time.Hour

// practiceTTL aliases PracticeTTL for internal use.
const practiceTTL = PracticeTTL

// PracticePosition extracts the answer position from a practice id
// WITHOUT verifying the signature. It exists for the issuance exclusion
// query (WORDLE_SPEC §5.2): recent rows are introspected to avoid
// re-dealing words the user already played. Only well-shaped ids parse;
// daily ids never do.
func PracticePosition(id string) (int, bool) {
	parts := strings.Split(id, ":")
	if len(parts) != 5 || parts[0] != "wordle" || parts[1] != "practice" {
		return 0, false
	}
	pos, err := strconv.Atoi(parts[2])
	if err != nil || pos < 0 {
		return 0, false
	}
	return pos, true
}

// practiceKey derives the signing key from the JWT secret with domain
// separation: a raw signing key must never be reused for a second
// purpose, and deriving avoids adding an environment variable
// (WORDLE_SPEC §5.1).
func practiceKey(jwtSecret string) []byte {
	sum := sha256.Sum256([]byte("wordle-practice-hmac:" + jwtSecret))
	return sum[:]
}

// SignPractice issues a practice challenge ID for one user and answer
// position.
func SignPractice(jwtSecret string, pos int, userID string, now time.Time) string {
	issued := now.Unix()
	msg := practiceMessage(pos, userID, issued)
	sig := hex.EncodeToString(hmacSHA256(practiceKey(jwtSecret), msg))[:16]
	return fmt.Sprintf("wordle:practice:%d:%d:%s", pos, issued, sig)
}

// ParsePractice verifies a practice challenge ID end-to-end: signature,
// user binding, and expiry. On any failure ok is false and callers must
// answer a uniform 404 — the failure reason is not a client's business.
// The position is range-checked by the caller via AnswerAt.
func ParsePractice(jwtSecret, id, userID string, now time.Time) (pos int, ok bool) {
	parts := strings.Split(id, ":")
	if len(parts) != 5 || parts[0] != "wordle" || parts[1] != "practice" {
		return 0, false
	}
	pos, err := strconv.Atoi(parts[2])
	if err != nil || pos < 0 {
		return 0, false
	}
	issued, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return 0, false
	}
	msg := practiceMessage(pos, userID, issued)
	want := hex.EncodeToString(hmacSHA256(practiceKey(jwtSecret), msg))[:16]
	if !hmac.Equal([]byte(want), []byte(parts[4])) {
		return 0, false
	}
	if now.Sub(time.Unix(issued, 0)) > practiceTTL {
		return 0, false
	}
	return pos, true
}

func practiceMessage(pos int, userID string, issued int64) string {
	return fmt.Sprintf("practice|%d|%s|%d", pos, userID, issued)
}

func hmacSHA256(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(msg))
	return mac.Sum(nil)
}
