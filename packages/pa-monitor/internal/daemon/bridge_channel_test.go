package daemon

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/pa-monitor/internal/bridge"
	pb "github.com/phillipgreenii/pa-monitor/internal/proto"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// fakeBridgeStream implements pb.PaMonitor_BridgeChannelServer
// (grpc.BidiStreamingServer[BridgeMsg, DaemonMsg]) over channels so the
// BridgeChannel handler can be driven without a real transport.
//
//   - Recv blocks on an inbound channel, returning io.EOF when the channel is
//     closed and ctx.Err() when the stream context is cancelled (matching real
//     gRPC's ctx-interruptible Recv).
//   - Send appends to a mutex-guarded slice so assertions are race-free.
//   - Context returns the test-controlled cancelable context.
//
// The embedded grpc.ServerStream (nil) supplies the SetHeader/SendHeader/
// SetTrailer/SendMsg/RecvMsg methods needed to satisfy the interface; the
// handler never calls them.
type fakeBridgeStream struct {
	grpc.ServerStream
	ctx    context.Context
	recvCh chan *pb.BridgeMsg

	mu   sync.Mutex
	sent []*pb.DaemonMsg
}

func newFakeBridgeStream(ctx context.Context) *fakeBridgeStream {
	return &fakeBridgeStream{ctx: ctx, recvCh: make(chan *pb.BridgeMsg, 8)}
}

func (f *fakeBridgeStream) Recv() (*pb.BridgeMsg, error) {
	select {
	case <-f.ctx.Done():
		return nil, f.ctx.Err()
	case m, ok := <-f.recvCh:
		if !ok {
			return nil, io.EOF
		}
		return m, nil
	}
}

func (f *fakeBridgeStream) Send(m *pb.DaemonMsg) error {
	f.mu.Lock()
	f.sent = append(f.sent, m)
	f.mu.Unlock()
	return nil
}

func (f *fakeBridgeStream) Context() context.Context { return f.ctx }

func (f *fakeBridgeStream) sentSnapshotCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, m := range f.sent {
		if m.GetSnapshot() != nil {
			n++
		}
	}
	return n
}

// waitFor polls cond until it is true or timeout elapses.
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

func newBridgeTestServer(t *testing.T) *server {
	t.Helper()
	srv := newServer(newSharedState())
	srv.bridges = bridge.NewRegistry(30 * time.Second)
	// Fast ticker so the periodic snapshot path is genuinely exercised
	// without a multi-second wait.
	srv.bridgeSnapshotInterval = 20 * time.Millisecond
	return srv
}

// bridgeLive reports whether the server's registry holds a fresh bridge member
// for serverPID.
func bridgeLive(srv *server, workspaceID string) bool {
	return srv.bridges.StatusForWorkspace(workspaceID) == bridge.Alive
}

// TestBridgeChannelRegisterPushesSnapshot covers the core happy path: Register
// attaches a live bridge and snapshots are pushed to the client. Cancelling the
// context tears the stream down and deregisters the bridge.
func TestBridgeChannelRegisterPushesSnapshot(t *testing.T) {
	srv := newBridgeTestServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := newFakeBridgeStream(ctx)

	errCh := make(chan error, 1)
	go func() { errCh <- srv.BridgeChannel(fake) }()

	const serverPID, bridgePID, wsID = 4321, 5678, "ws-1"
	fake.recvCh <- &pb.BridgeMsg{Kind: &pb.BridgeMsg_Register{Register: &pb.Register{
		BridgePid:   bridgePID,
		ServerPid:   serverPID,
		WorkspaceId: "ws-1",
	}}}

	// (a) registry gains a live bridge.
	if !waitFor(t, 2*time.Second, func() bool { return bridgeLive(srv, wsID) }) {
		t.Fatalf("bridge %d never became live", bridgePID)
	}

	// (b) a snapshot reaches the client's Send side (immediate-on-register
	// plus the periodic ticker).
	if !waitFor(t, 2*time.Second, func() bool { return fake.sentSnapshotCount() >= 1 }) {
		t.Fatalf("no snapshot reached Send")
	}
	// Periodic ticker keeps producing snapshots.
	if !waitFor(t, 2*time.Second, func() bool { return fake.sentSnapshotCount() >= 2 }) {
		t.Fatalf("snapshot ticker did not keep pushing (got %d)", fake.sentSnapshotCount())
	}

	// Teardown via ctx cancel deregisters the bridge and returns.
	cancel()
	if !waitFor(t, 2*time.Second, func() bool { return !bridgeLive(srv, wsID) }) {
		t.Fatalf("bridge not deregistered after ctx cancel")
	}
	select {
	case <-errCh: //nolint:errcheck // test waits only for the goroutine to stop; its result is not under test here
	case <-time.After(2 * time.Second):
		t.Fatalf("BridgeChannel did not return after ctx cancel")
	}
}

// TestBridgeChannelHeartbeatRefreshesMember verifies a Heartbeat keeps the
// registered bridge live (it is dispatched to Registry.Heartbeat under the
// stream's registered server PID).
func TestBridgeChannelHeartbeatRefreshesMember(t *testing.T) {
	srv := newBridgeTestServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := newFakeBridgeStream(ctx)
	go func() { _ = srv.BridgeChannel(fake) }()

	const serverPID, bridgePID, wsID = 8100, 8101, "ws-hb"
	fake.recvCh <- &pb.BridgeMsg{Kind: &pb.BridgeMsg_Register{Register: &pb.Register{
		BridgePid: bridgePID, ServerPid: serverPID, WorkspaceId: "ws-hb",
	}}}
	if !waitFor(t, 2*time.Second, func() bool { return bridgeLive(srv, wsID) }) {
		t.Fatalf("bridge never became live")
	}
	// A Heartbeat should be accepted without error and keep the member alive.
	fake.recvCh <- &pb.BridgeMsg{Kind: &pb.BridgeMsg_Heartbeat{Heartbeat: &pb.Heartbeat{
		BridgePid: bridgePID,
	}}}
	// Give the reader a moment to process, then confirm still live.
	time.Sleep(50 * time.Millisecond)
	if !bridgeLive(srv, wsID) {
		t.Fatalf("bridge not live after heartbeat")
	}
}

// TestBridgeChannelCtxCancelDeregisters verifies teardown on context
// cancellation: the bridge is deregistered and the handler returns.
func TestBridgeChannelCtxCancelDeregisters(t *testing.T) {
	srv := newBridgeTestServer(t)

	ctx, cancel := context.WithCancel(context.Background())
	fake := newFakeBridgeStream(ctx)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.BridgeChannel(fake) }()

	const serverPID, wsID = 7000, "ws-x"
	fake.recvCh <- &pb.BridgeMsg{Kind: &pb.BridgeMsg_Register{Register: &pb.Register{
		BridgePid: 7001, ServerPid: serverPID, WorkspaceId: "ws-x",
	}}}
	if !waitFor(t, 2*time.Second, func() bool { return bridgeLive(srv, wsID) }) {
		t.Fatalf("bridge never became live")
	}

	cancel()

	if !waitFor(t, 2*time.Second, func() bool { return !bridgeLive(srv, wsID) }) {
		t.Fatalf("bridge not deregistered after ctx cancel")
	}
	select {
	case <-errCh: //nolint:errcheck // test waits only for the goroutine to stop; its result is not under test here
	case <-time.After(2 * time.Second):
		t.Fatalf("BridgeChannel did not return after ctx cancel")
	}
}

// TestBridgeChannelNilBridgesReturnsFailedPrecondition verifies that a
// server constructed with a nil bridge registry (the state serve() leaves it
// in when no bridges/cmuxAncestor were supplied — see server.go's serve()
// comment) rejects BridgeChannel with a FailedPrecondition status instead of
// panicking in AttachStream. RegisterBridge already guards this case
// (server.go); BridgeChannel must too.
func TestBridgeChannelNilBridgesReturnsFailedPrecondition(t *testing.T) {
	srv := newServer(newSharedState())
	// srv.bridges is intentionally left nil (as it is by default).

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := newFakeBridgeStream(ctx)
	// Drive one Register through the fake stream: with a working guard the
	// handler must return before ever reading it, so it just sits unread in
	// the buffered channel.
	fake.recvCh <- &pb.BridgeMsg{Kind: &pb.BridgeMsg_Register{Register: &pb.Register{
		BridgePid: 1, ServerPid: 2, WorkspaceId: "ws-nil-bridges",
	}}}

	err := srv.BridgeChannel(fake)
	if err == nil {
		t.Fatalf("BridgeChannel(nil bridges) returned nil error, want FailedPrecondition")
	}
	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("BridgeChannel(nil bridges) returned non-status error: %v", err)
	}
	if st.Code() != codes.FailedPrecondition {
		t.Fatalf("BridgeChannel(nil bridges) code = %v, want %v", st.Code(), codes.FailedPrecondition)
	}
}

// TestBridgeChannelRejectsRegisterWithoutWorkspaceID verifies a Register with
// an empty workspace id is rejected (no bridge attached), even when it carries
// a valid server pid.
func TestBridgeChannelRejectsRegisterWithoutWorkspaceID(t *testing.T) {
	srv := newBridgeTestServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := newFakeBridgeStream(ctx)
	go func() { _ = srv.BridgeChannel(fake) }()

	fake.recvCh <- &pb.BridgeMsg{Kind: &pb.BridgeMsg_Register{Register: &pb.Register{
		BridgePid: 1234, ServerPid: 99, WorkspaceId: "",
	}}}
	time.Sleep(80 * time.Millisecond)
	if got := srv.bridges.BridgePIDs(""); got != nil {
		t.Fatalf("Register without workspace_id attached a bridge: %v", got)
	}
}

// TestBridgeChannelReconnectSamePIDSurvivesOldStreamTeardown reproduces the
// "cmux (no bridge)" bug: a bridge that re-dials keeps its pid, so when the old
// stream's handler tears down after the new stream registered, it used to
// Deregister the new stream's member and Heartbeat (a no-op for a missing
// member) never restored it. Register, disconnect and reconnect must read
// Alive, Stale and Alive.
func TestBridgeChannelReconnectSamePIDSurvivesOldStreamTeardown(t *testing.T) {
	srv := newBridgeTestServer(t)
	const wsID = "ws-flap"
	reg := func() *pb.BridgeMsg {
		return &pb.BridgeMsg{Kind: &pb.BridgeMsg_Register{Register: &pb.Register{
			BridgePid: 777, ServerPid: 1, WorkspaceId: wsID,
		}}}
	}
	hb := &pb.BridgeMsg{Kind: &pb.BridgeMsg_Heartbeat{Heartbeat: &pb.Heartbeat{BridgePid: 777}}}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	s1 := newFakeBridgeStream(ctx1)
	go func() { _ = srv.BridgeChannel(s1) }()
	s1.recvCh <- reg()
	if !waitFor(t, 2*time.Second, func() bool { return bridgeLive(srv, wsID) }) {
		t.Fatal("first stream never registered")
	}

	// Disconnect: reads "bridge disconnected" (Stale), not "no bridge".
	cancel1()
	if !waitFor(t, 2*time.Second, func() bool { return srv.bridges.StatusForWorkspace(wsID) == bridge.Stale }) {
		t.Fatalf("after disconnect: got %v, want Stale", srv.bridges.StatusForWorkspace(wsID))
	}

	// Reconnect (same pid): Alive again.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	s2 := newFakeBridgeStream(ctx2)
	go func() { _ = srv.BridgeChannel(s2) }()
	s2.recvCh <- reg()
	if !waitFor(t, 2*time.Second, func() bool { return bridgeLive(srv, wsID) }) {
		t.Fatal("reconnect never made the bridge live")
	}

	// Overlap: a third stream registers while the second is still open; the
	// second's late teardown must not unregister the third.
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	s3 := newFakeBridgeStream(ctx3)
	go func() { _ = srv.BridgeChannel(s3) }()
	s3.recvCh <- reg()
	time.Sleep(50 * time.Millisecond)
	cancel2()
	time.Sleep(100 * time.Millisecond)
	s3.recvCh <- hb
	if got := srv.bridges.StatusForWorkspace(wsID); got != bridge.Alive {
		t.Fatalf("after old stream teardown: got %v, want Alive", got)
	}
}
