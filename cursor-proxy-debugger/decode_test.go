package proxydebugger

import (
	"encoding/hex"
	"strings"
	"testing"

	"cursor/gen/agentv1"
	"cursor/gen/aiserverv1"

	"google.golang.org/protobuf/proto"
)

func TestDecodeUnaryBidiAppendSupportsBinaryAndHex(t *testing.T) {
	inner := &agentv1.AgentClientMessage{
		Message: &agentv1.AgentClientMessage_ClientHeartbeat{
			ClientHeartbeat: &agentv1.ClientHeartbeat{},
		},
	}
	innerBytes, err := proto.Marshal(inner)
	if err != nil {
		t.Fatalf("marshal inner: %v", err)
	}

	cases := []struct {
		name string
		req  *aiserverv1.BidiAppendRequest
	}{
		{
			name: "grok build data_binary",
			req: &aiserverv1.BidiAppendRequest{
				RequestId:   &aiserverv1.BidiRequestId{RequestId: "req-bin"},
				AppendSeqno: 1,
				DataBinary:  innerBytes,
			},
		},
		{
			name: "legacy cursor hex data",
			req: &aiserverv1.BidiAppendRequest{
				RequestId:   &aiserverv1.BidiRequestId{RequestId: "req-hex"},
				AppendSeqno: 2,
				Data:        hex.EncodeToString(innerBytes),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := proto.Marshal(tc.req)
			if err != nil {
				t.Fatalf("marshal request: %v", err)
			}
			decoded, kind, reqID, err := decodeUnary("/aiserver.v1.BidiService/BidiAppend", raw)
			if err != nil {
				t.Fatalf("decodeUnary() error = %v", err)
			}
			if kind != "client_heartbeat" {
				t.Fatalf("kind = %q, want client_heartbeat", kind)
			}
			if reqID != tc.req.GetRequestId().GetRequestId() {
				t.Fatalf("requestID = %q, want %q", reqID, tc.req.GetRequestId().GetRequestId())
			}
			if !strings.Contains(decoded, `"agent_client_kind": "client_heartbeat"`) {
				t.Fatalf("decoded json missing agent_client_kind:\n%s", decoded)
			}
		})
	}
}
