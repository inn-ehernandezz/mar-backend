package processing

import (
	"slices"
	"testing"
)

func TestFuseResultsUsesRanksAndPreservesCitations(t *testing.T) {
	start, end := int64(1500), int64(1501)
	frame := Result{FragmentID: "frame", ResourceID: "video", StartMS: &start, EndMS: &end, Score: 0.1}
	text := Result{FragmentID: "text", ResourceID: "document", Score: 0.99}
	image := Result{FragmentID: "image", ResourceID: "photo", Score: 0.8}

	got := fuseResults([]Result{text, frame}, []Result{image, frame}, 3)
	ids := []string{got[0].FragmentID, got[1].FragmentID, got[2].FragmentID}
	if !slices.Equal(ids, []string{"frame", "text", "image"}) {
		t.Fatalf("unexpected fused order: %v", ids)
	}
	if got[0].StartMS == nil || *got[0].StartMS != start || got[0].ResourceID != "video" {
		t.Fatalf("lost the original citation: %+v", got[0])
	}
}
