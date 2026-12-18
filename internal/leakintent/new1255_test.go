package leakintent

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/aub"
)

// NEW_1255 (AUCOM #48): that a person opened the review of a request is kept
// with the request, so a restarted Companion can say `reviewing` again.
func TestAReviewedRequestIsKeptReviewedAcrossReadsAndRedelivery(t *testing.T) {
	path := Path(t.TempDir())
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	a := aub.LeakTestLink{AssetID: "mapa", Revision: 3, ContentSHA256: digest, RequestID: strings.Repeat("a", 32)}
	b := aub.LeakTestLink{AssetID: "mapb", Revision: 7, ContentSHA256: digest, RequestID: strings.Repeat("b", 32)}
	for _, link := range []aub.LeakTestLink{a, b} {
		if err := Receive(path, link, now); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := MarkReviewed(path, strings.Repeat("c", 32), now); err != nil || found {
		t.Fatalf("a request that is not pending was marked: %v, %v", found, err)
	}
	if found, err := MarkReviewed(path, a.RequestID, now.Add(time.Minute)); err != nil || !found {
		t.Fatalf("MarkReviewed(a) = %v, %v", found, err)
	}
	// Marked again: the first time stays.
	if _, err := MarkReviewed(path, a.RequestID, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	at := now.Add(3 * time.Minute)
	list, err := List(path, at)
	if err != nil || len(list) != 2 {
		t.Fatalf("List: %+v, %v", list, err)
	}
	if list[0].ReviewedAt == nil || !list[0].ReviewedAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("the review of a was not kept from the first time: %v", list[0].ReviewedAt)
	}
	if list[1].ReviewedAt != nil {
		t.Fatalf("b, which nobody opened, reads as reviewed: %v", list[1].ReviewedAt)
	}
	// The same bytes delivered again renew the lifetime and keep the review.
	if err := Receive(path, a, at); err != nil {
		t.Fatal(err)
	}
	if got, _ := Get(path, a.RequestID, at); got == nil || got.ReviewedAt == nil || !got.ExpiresAt.Equal(at.Add(Lifetime)) {
		t.Fatalf("a redelivery lost the review or the renewed lifetime: %+v", got)
	}
	// The same id naming other bytes is a new question: not reviewed.
	other := a
	other.Revision = 4
	if err := Receive(path, other, at); err != nil {
		t.Fatal(err)
	}
	if got, _ := Get(path, a.RequestID, at); got == nil || got.Request != other || got.ReviewedAt != nil {
		t.Fatalf("other bytes under the id inherited the review: %+v", got)
	}
}

// A file an older Companion wrote has no `reviewed_at`, and reads as not
// reviewed; a request that was consumed takes its review with it.
func TestAnOlderFileReadsAsNotReviewedAndAConsumedRequestLeavesNothing(t *testing.T) {
	path := Path(t.TempDir())
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	a := aub.LeakTestLink{AssetID: "mapa", Revision: 3, ContentSHA256: digest, RequestID: strings.Repeat("a", 32)}
	if err := Receive(path, a, now); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "reviewed_at") {
		t.Fatalf("an unreviewed request writes a reviewed_at: %s (%v)", raw, err)
	}
	if got, _ := Get(path, a.RequestID, now); got == nil || got.ReviewedAt != nil {
		t.Fatalf("a file with no reviewed_at reads as reviewed: %+v", got)
	}
	if _, err := MarkReviewed(path, a.RequestID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := Consume(path, a.RequestID, now); err != nil {
		t.Fatal(err)
	}
	if list, _ := List(path, now); len(list) != 0 {
		t.Fatalf("a consumed request is still listed: %+v", list)
	}
}
