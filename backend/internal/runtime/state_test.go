package runtime

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestNewStateCreatesPendingRunAndNodes(t *testing.T) {
	t.Parallel()

	state, err := NewState([]string{"search", "final"})
	if err != nil {
		t.Fatalf("NewState() error = %v", err)
	}

	snapshot := state.Snapshot()
	if snapshot.Status != RunPending || snapshot.Version != 0 {
		t.Fatalf("Snapshot() = %+v, want pending version 0", snapshot)
	}
	if snapshot.Nodes["search"].Status != NodePending || snapshot.Nodes["final"].Status != NodePending {
		t.Fatalf("node states = %+v, want pending", snapshot.Nodes)
	}
}

func TestNewStateRejectsInvalidNodeIDs(t *testing.T) {
	t.Parallel()

	for _, nodeIDs := range [][]string{{""}, {"same", "same"}} {
		if _, err := NewState(nodeIDs); err == nil {
			t.Fatalf("NewState(%v) error = nil, want error", nodeIDs)
		}
	}
}

func TestStateTracksTransitionsAndRetryAttempts(t *testing.T) {
	t.Parallel()

	state := mustState(t, "node")
	mustTransitionRun(t, state, RunRunning)
	mustTransitionNode(t, state, "node", NodeReady)
	mustTransitionNode(t, state, "node", NodeRunning)
	mustTransitionNode(t, state, "node", NodeRetrying)
	mustTransitionNode(t, state, "node", NodeRunning)
	mustTransitionNode(t, state, "node", NodeSuccess)
	mustTransitionRun(t, state, RunSuccess)

	snapshot := state.Snapshot()
	if snapshot.Status != RunSuccess || snapshot.Nodes["node"].Status != NodeSuccess {
		t.Fatalf("Snapshot() = %+v, want successful run and node", snapshot)
	}
	wantAttempts := []Attempt{
		{Number: 1, Status: NodeFailed},
		{Number: 2, Status: NodeSuccess},
	}
	if !reflect.DeepEqual(snapshot.Nodes["node"].Attempts, wantAttempts) {
		t.Fatalf("attempts = %#v, want %#v", snapshot.Nodes["node"].Attempts, wantAttempts)
	}
	if snapshot.Version != 7 {
		t.Fatalf("Version = %d, want 7", snapshot.Version)
	}
}

func TestNewResumeAttemptPreservesUncertainAttempt(t *testing.T) {
	t.Parallel()
	started := time.Now().UTC()
	attempts := []Attempt{{Number: 1, Status: NodeRunning, Trigger: AttemptInitial, StartedAt: &started}}
	resumed := NewResumeAttempt(attempts, 2, started.Add(time.Second))
	if len(resumed) != 2 || resumed[0].Status != NodeRunning || resumed[0].Trigger != AttemptInitial {
		t.Fatalf("resumed attempts = %+v", resumed)
	}
	if resumed[1].Number != 2 || resumed[1].Trigger != AttemptResume || resumed[1].ResumeGeneration != 2 {
		t.Fatalf("resume attempt = %+v", resumed[1])
	}
}

func TestInvalidTransitionDoesNotMutateState(t *testing.T) {
	t.Parallel()

	state := mustState(t, "node")
	mustTransitionRun(t, state, RunCancelled)
	before := state.Snapshot()

	err := state.TransitionRun(RunRunning)
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("TransitionRun() error = %v, want ErrInvalidTransition", err)
	}
	if after := state.Snapshot(); !reflect.DeepEqual(after, before) {
		t.Fatalf("state changed after invalid transition: before=%+v after=%+v", before, after)
	}
}

func TestRunCancellationConvergesNonterminalNodes(t *testing.T) {
	t.Parallel()

	state := mustState(t, "pending", "running", "finished")
	mustTransitionRun(t, state, RunRunning)
	mustTransitionNode(t, state, "running", NodeReady)
	mustTransitionNode(t, state, "running", NodeRunning)
	mustTransitionNode(t, state, "finished", NodeReady)
	mustTransitionNode(t, state, "finished", NodeRunning)
	mustTransitionNode(t, state, "finished", NodeSuccess)
	mustTransitionRun(t, state, RunCancelled)

	snapshot := state.Snapshot()
	if snapshot.Nodes["pending"].Status != NodeCancelled || snapshot.Nodes["running"].Status != NodeCancelled {
		t.Fatalf("cancelled node states = %+v", snapshot.Nodes)
	}
	if snapshot.Nodes["finished"].Status != NodeSuccess {
		t.Fatalf("finished node status = %s, want success", snapshot.Nodes["finished"].Status)
	}
	if got := snapshot.Nodes["running"].Attempts; len(got) != 1 || got[0].Status != NodeCancelled {
		t.Fatalf("running attempts = %#v, want cancelled attempt", got)
	}
}

func TestRunFailureConvergesRemainingNodes(t *testing.T) {
	t.Parallel()

	state := mustState(t, "failed", "blocked")
	mustTransitionRun(t, state, RunRunning)
	mustTransitionNode(t, state, "failed", NodeReady)
	mustTransitionNode(t, state, "failed", NodeRunning)
	mustTransitionNode(t, state, "failed", NodeFailed)
	mustTransitionRun(t, state, RunFailed)

	snapshot := state.Snapshot()
	if snapshot.Nodes["failed"].Status != NodeFailed {
		t.Fatalf("failed node status = %s, want failed", snapshot.Nodes["failed"].Status)
	}
	if snapshot.Nodes["blocked"].Status != NodeCancelled {
		t.Fatalf("blocked node status = %s, want cancelled", snapshot.Nodes["blocked"].Status)
	}
}

func TestSnapshotIsIsolatedAndSafeForConcurrentReaders(t *testing.T) {
	t.Parallel()

	state := mustState(t, "node")
	snapshot := state.Snapshot()
	delete(snapshot.Nodes, "node")
	if _, exists := state.Snapshot().Nodes["node"]; !exists {
		t.Fatal("mutating snapshot changed state")
	}

	var waitGroup sync.WaitGroup
	for range 20 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for range 100 {
				_ = state.Snapshot()
			}
		}()
	}
	waitGroup.Wait()
}

func mustState(t *testing.T, nodeIDs ...string) *State {
	t.Helper()
	state, err := NewState(nodeIDs)
	if err != nil {
		t.Fatalf("NewState() error = %v", err)
	}
	return state
}

func mustTransitionRun(t *testing.T, state *State, status RunStatus) {
	t.Helper()
	if err := state.TransitionRun(status); err != nil {
		t.Fatalf("TransitionRun(%s) error = %v", status, err)
	}
}

func mustTransitionNode(t *testing.T, state *State, nodeID string, status NodeStatus) {
	t.Helper()
	if err := state.TransitionNode(nodeID, status); err != nil {
		t.Fatalf("TransitionNode(%s, %s) error = %v", nodeID, status, err)
	}
}
