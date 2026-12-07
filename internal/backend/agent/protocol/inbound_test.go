package protocol

import (
	"encoding/hex"
	"testing"

	"cursor/gen/agentv1"
	"cursor/gen/aiserverv1"

	"google.golang.org/protobuf/proto"
)

func TestDecodeBidiAppendRequestSupportsBinaryAndLegacyHex(t *testing.T) {
	heartbeat := &agentv1.AgentClientMessage{
		Message: &agentv1.AgentClientMessage_ClientHeartbeat{
			ClientHeartbeat: &agentv1.ClientHeartbeat{},
		},
	}
	heartbeatBytes, err := proto.Marshal(heartbeat)
	if err != nil {
		t.Fatalf("marshal heartbeat: %v", err)
	}

	execMsg := &agentv1.AgentClientMessage{
		Message: &agentv1.AgentClientMessage_ExecClientMessage{
			ExecClientMessage: &agentv1.ExecClientMessage{},
		},
	}
	execBytes, err := proto.Marshal(execMsg)
	if err != nil {
		t.Fatalf("marshal exec msg: %v", err)
	}

	t.Run("grok build binary data_binary", func(t *testing.T) {
		req := &aiserverv1.BidiAppendRequest{
			RequestId:   &aiserverv1.BidiRequestId{RequestId: "req-bin"},
			AppendSeqno: 0,
			DataBinary:  heartbeatBytes,
		}
		got, kind, err := DecodeBidiAppendRequest(req)
		if err != nil {
			t.Fatalf("DecodeBidiAppendRequest(binary) error = %v", err)
		}
		if got == nil || kind != "client_heartbeat" {
			t.Fatalf("got (%v, %q), want non-nil client_heartbeat", got, kind)
		}
	})

	t.Run("legacy cursor hex data", func(t *testing.T) {
		req := &aiserverv1.BidiAppendRequest{
			RequestId:   &aiserverv1.BidiRequestId{RequestId: "req-hex"},
			AppendSeqno: 0,
			Data:        hex.EncodeToString(execBytes),
		}
		got, kind, err := DecodeBidiAppendRequest(req)
		if err != nil {
			t.Fatalf("DecodeBidiAppendRequest(hex) error = %v", err)
		}
		if got == nil || kind != "exec_client_message" {
			t.Fatalf("got (%v, %q), want non-nil exec_client_message", got, kind)
		}
	})

	t.Run("data_binary takes precedence when both present", func(t *testing.T) {
		req := &aiserverv1.BidiAppendRequest{
			RequestId:   &aiserverv1.BidiRequestId{RequestId: "req-both"},
			AppendSeqno: 0,
			Data:        hex.EncodeToString(execBytes),
			DataBinary:  heartbeatBytes,
		}
		got, kind, err := DecodeBidiAppendRequest(req)
		if err != nil {
			t.Fatalf("DecodeBidiAppendRequest(both) error = %v", err)
		}
		if got == nil || kind != "client_heartbeat" {
			t.Fatalf("got (%v, %q), want binary client_heartbeat to take precedence", got, kind)
		}
	})

	t.Run("nil and empty return nil without error", func(t *testing.T) {
		if got, kind, err := DecodeBidiAppendRequest(nil); err != nil || got != nil || kind != "" {
			t.Fatalf("DecodeBidiAppendRequest(nil) = (%v, %q, %v), want (nil, \"\", nil)", got, kind, err)
		}
		if got, kind, err := DecodeBidiAppendRequest(&aiserverv1.BidiAppendRequest{}); err != nil || got != nil || kind != "" {
			t.Fatalf("DecodeBidiAppendRequest(empty) = (%v, %q, %v), want (nil, \"\", nil)", got, kind, err)
		}
	})

	t.Run("invalid binary or hex returns error", func(t *testing.T) {
		if _, _, err := DecodeBidiAppendRequest(&aiserverv1.BidiAppendRequest{DataBinary: []byte{0xff, 0xff, 0xff}}); err == nil {
			t.Fatal("expected error for invalid protobuf bytes in data_binary")
		}
		if _, _, err := DecodeBidiAppendRequest(&aiserverv1.BidiAppendRequest{Data: "not-valid-hex"}); err == nil {
			t.Fatal("expected error for invalid hex in data")
		}
	})
}
