package otel

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"strings"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var errFanoutSemanticPayloadUnavailable = errors.New("fanout semantic payload is unavailable for transcoding")

const fanoutEncodeConcurrency = 2

type fanoutEncodeResult struct {
	plan fanoutEncodedPlan
	err  error
}

type fanoutPlanDisposition uint8

const (
	fanoutPlanNotRequired fanoutPlanDisposition = iota
	fanoutPlanAppend
)

type fanoutEncodedPlan struct {
	disposition fanoutPlanDisposition
	record      realtime.FanoutRecord
}

type fanoutInbound struct {
	protocol, contentType, contentEncoding string
	body                                   []byte
}

// AppendHTTP keeps exact HTTP entity bytes only when the original destination
// has the same transport and encoding. Receiver callers pass the decoded proto
// so a different original transport can be reconstructed.
func (planner *FanoutPlanner) AppendHTTP(
	ctx context.Context,
	signal Signal,
	envelope realtime.CaptureEnvelope,
	messages ...proto.Message,
) (realtime.FanoutRecord, error) {
	inbound := fanoutInbound{
		protocol: "http", contentType: envelope.ContentType,
		contentEncoding: envelope.ContentEncoding, body: envelope.Payload,
	}
	return planner.appendEncoded(ctx, signal, envelope, inbound, firstMessage(messages))
}

// AppendGRPC stores deterministic protobuf rather than claiming access to the
// original compressed gRPC frame, and transcodes for an HTTP destination.
func (planner *FanoutPlanner) AppendGRPC(
	ctx context.Context,
	signal Signal,
	envelope realtime.CaptureEnvelope,
	message proto.Message,
) (realtime.FanoutRecord, error) {
	return planner.appendEncoded(ctx, signal, envelope, fanoutInbound{protocol: "grpc"}, message)
}

func (planner *FanoutPlanner) appendEncoded(
	ctx context.Context,
	signal Signal,
	envelope realtime.CaptureEnvelope,
	inbound fanoutInbound,
	message proto.Message,
) (realtime.FanoutRecord, error) {
	plan, err := planner.runBoundedEncode(ctx, func() (fanoutEncodedPlan, error) {
		return planner.planEncoded(signal, envelope, inbound, message)
	})
	if err != nil {
		return realtime.FanoutRecord{}, err
	}
	if plan.disposition == fanoutPlanNotRequired {
		return realtime.FanoutRecord{}, nil
	}
	if err := ctx.Err(); err != nil {
		return realtime.FanoutRecord{}, err
	}
	return plan.record, planner.append(ctx, plan.record)
}

func (planner *FanoutPlanner) planEncoded(
	signal Signal,
	envelope realtime.CaptureEnvelope,
	inbound fanoutInbound,
	message proto.Message,
) (fanoutEncodedPlan, error) {
	source, destination, ok, err := planner.resolveDestination(signal, envelope)
	if err != nil || !ok {
		return fanoutEncodedPlan{disposition: fanoutPlanNotRequired}, err
	}
	var record realtime.FanoutRecord
	if destination.protocol == "grpc" {
		record, err = planner.grpcRecord(signal, envelope, source, destination, message)
	} else {
		record, err = planner.httpRecord(signal, envelope, source, destination, inbound, message)
	}
	if err != nil {
		return fanoutEncodedPlan{}, err
	}
	return fanoutEncodedPlan{disposition: fanoutPlanAppend, record: record}, nil
}

func (planner *FanoutPlanner) runBoundedEncode(
	ctx context.Context,
	encode func() (fanoutEncodedPlan, error),
) (fanoutEncodedPlan, error) {
	select {
	case planner.encodeSlots <- struct{}{}:
	case <-ctx.Done():
		return fanoutEncodedPlan{}, ctx.Err()
	}
	result := make(chan fanoutEncodeResult, 1)
	go func() {
		defer func() { <-planner.encodeSlots }()
		plan, err := encode()
		result <- fanoutEncodeResult{plan: plan, err: err}
	}()
	select {
	case encoded := <-result:
		if err := ctx.Err(); err != nil {
			return fanoutEncodedPlan{}, err
		}
		return encoded.plan, encoded.err
	case <-ctx.Done():
		return fanoutEncodedPlan{}, ctx.Err()
	}
}

func (planner *FanoutPlanner) grpcRecord(
	signal Signal,
	envelope realtime.CaptureEnvelope,
	source overlay.Source,
	destination Destination,
	message proto.Message,
) (realtime.FanoutRecord, error) {
	body, err := deterministicProto(message)
	if err != nil {
		return realtime.FanoutRecord{}, err
	}
	metadata := planner.safeMetadata(destination.metadata)
	record, err := planner.baseRecord(signal, envelope, source, destination, nil, metadata)
	if err != nil {
		return realtime.FanoutRecord{}, err
	}
	record.Body, record.GRPCMethod = body, firstNonEmpty(destination.grpcMethod, signal.grpcMethod())
	record.GRPCCompressor = destination.grpcCompressor
	record.ContentType, record.Metadata = "application/x-protobuf", metadata
	return record, nil
}

func (planner *FanoutPlanner) httpRecord(
	signal Signal,
	envelope realtime.CaptureEnvelope,
	source overlay.Source,
	destination Destination,
	inbound fanoutInbound,
	message proto.Message,
) (realtime.FanoutRecord, error) {
	contentType, contentEncoding := targetHTTPEncoding(destination, inbound)
	body, err := httpFanoutBody(destination, inbound, message, contentType, contentEncoding)
	if err != nil {
		return realtime.FanoutRecord{}, err
	}
	headers := planner.safeHeaders(destination.headers)
	record, err := planner.baseRecord(signal, envelope, source, destination, headers, nil)
	if err != nil {
		return realtime.FanoutRecord{}, err
	}
	record.Body, record.Headers = body, headers
	record.ContentType, record.ContentEncoding = contentType, contentEncoding
	return record, nil
}

func targetHTTPEncoding(destination Destination, inbound fanoutInbound) (string, string) {
	contentType := destination.contentType
	if contentType == "" {
		contentType = inbound.contentType
		if inbound.protocol != "http" {
			contentType = "application/x-protobuf"
		}
	}
	contentEncoding := destination.contentEncoding
	if destination.contentType == "" && destination.contentEncoding == "" {
		contentEncoding = inbound.contentEncoding
	}
	return contentType, contentEncoding
}

func httpFanoutBody(
	destination Destination,
	inbound fanoutInbound,
	message proto.Message,
	contentType, contentEncoding string,
) ([]byte, error) {
	if rawHTTPCompatible(destination, inbound, contentType, contentEncoding) {
		return append([]byte(nil), inbound.body...), nil
	}
	if message == nil {
		return nil, errFanoutSemanticPayloadUnavailable
	}
	body, err := marshalHTTPFanout(message, contentType)
	if err != nil {
		return nil, err
	}
	return encodeHTTPFanout(body, contentEncoding)
}

func rawHTTPCompatible(destination Destination, inbound fanoutInbound, contentType, contentEncoding string) bool {
	return destination.protocol == "http" && inbound.protocol == "http" &&
		strings.EqualFold(strings.TrimSpace(contentType), strings.TrimSpace(inbound.contentType)) &&
		strings.EqualFold(strings.TrimSpace(contentEncoding), strings.TrimSpace(inbound.contentEncoding))
}

func marshalHTTPFanout(message proto.Message, contentType string) ([]byte, error) {
	if strings.EqualFold(strings.TrimSpace(contentType), "application/json") {
		body, err := protojson.MarshalOptions{}.Marshal(message)
		if err != nil {
			return nil, errors.New("encode fanout JSON")
		}
		return body, nil
	}
	return deterministicProto(message)
}

func deterministicProto(message proto.Message) ([]byte, error) {
	if message == nil {
		return nil, errFanoutSemanticPayloadUnavailable
	}
	body, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		return nil, errors.New("encode deterministic fanout protobuf")
	}
	return body, nil
}

func encodeHTTPFanout(body []byte, contentEncoding string) ([]byte, error) {
	if contentEncoding == "" || strings.EqualFold(contentEncoding, "identity") {
		return body, nil
	}
	var result bytes.Buffer
	writer := gzip.NewWriter(&result)
	if _, err := writer.Write(body); err != nil {
		return nil, errors.New("compress fanout HTTP body")
	}
	if err := writer.Close(); err != nil {
		return nil, errors.New("finish fanout HTTP body")
	}
	return result.Bytes(), nil
}

func firstMessage(messages []proto.Message) proto.Message {
	if len(messages) == 0 {
		return nil
	}
	return messages[0]
}
