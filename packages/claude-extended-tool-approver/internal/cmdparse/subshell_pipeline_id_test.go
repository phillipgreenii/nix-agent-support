package cmdparse

import "testing"

// Each pipeline in a subshell or list must get its own PipelineID, so leaves of
// unrelated pipelines are never mistaken for stages of one pipeline.
func TestParse_SubshellPipelinesHaveDistinctIDs(t *testing.T) {
	leaves := Parse("(cd sub && just a | tail; just b | tail)")
	if len(leaves) != 5 {
		t.Fatalf("got %d leaves, want 5: %+v", len(leaves), leaves)
	}
	want := []struct {
		raw string
		idx int
	}{{"cd sub", 0}, {"just a", 0}, {"tail", 1}, {"just b", 0}, {"tail", 1}}
	for i, w := range want {
		if leaves[i].Raw != w.raw || leaves[i].PipelineIndex != w.idx {
			t.Errorf("leaf %d = %q idx %d, want %q idx %d", i, leaves[i].Raw, leaves[i].PipelineIndex, w.raw, w.idx)
		}
	}
	if leaves[1].PipelineID != leaves[2].PipelineID {
		t.Errorf("stages of pipeline 1 differ: %d vs %d", leaves[1].PipelineID, leaves[2].PipelineID)
	}
	if leaves[3].PipelineID != leaves[4].PipelineID {
		t.Errorf("stages of pipeline 2 differ: %d vs %d", leaves[3].PipelineID, leaves[4].PipelineID)
	}
	ids := map[int]bool{leaves[0].PipelineID: true, leaves[1].PipelineID: true, leaves[3].PipelineID: true}
	if len(ids) != 3 {
		t.Errorf("cd, pipeline 1 and pipeline 2 must have distinct PipelineIDs, got %d, %d, %d",
			leaves[0].PipelineID, leaves[1].PipelineID, leaves[3].PipelineID)
	}
}
