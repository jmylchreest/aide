package adapter

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// Model the pre-token daemon's wire surface. Any call reaching a legacy
// handler could mutate a task without returning or verifying a receipt.
func TestTokenWorkerAgainstLegacyDaemon(t *testing.T) {
	l := bufconn.Listen(1 << 20)
	server := grpc.NewServer(grpc.UnaryInterceptor(func(_ context.Context, _ any, info *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
		t.Errorf("unexpected legacy write %s", info.FullMethod)
		return nil, status.Error(codes.Internal, "legacy write")
	}))
	desc := grpcapi.TaskService_ServiceDesc
	desc.Methods = nil
	for _, m := range grpcapi.TaskService_ServiceDesc.Methods {
		if m.MethodName == "Claim" || m.MethodName == "Complete" {
			desc.Methods = append(desc.Methods, m)
		}
	}
	server.RegisterService(&desc, &grpcapi.UnimplementedTaskServiceServer{})
	go server.Serve(l)
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///legacy", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	s := NewStoreAdapter(&grpcapi.Client{Task: grpcapi.NewTaskServiceClient(conn)})
	_, claim := s.ClaimTask("task", "worker")
	_, handoff := s.HandoffTask(memory.TaskHandoff{TaskID: "task", AgentID: "worker"})
	for name, err := range map[string]error{"claim": claim, "handoff": handoff, "complete": s.CompleteClaim("task", "done", "receipt")} {
		if status.Code(err) != codes.Unimplemented || !strings.Contains(err.Error(), "restart") {
			t.Errorf("%s: expected upgrade advice, got %v", name, err)
		}
	}
}
