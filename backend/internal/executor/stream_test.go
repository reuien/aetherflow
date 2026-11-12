package executor

import (
	"bufio"
	"context"
	"errors"
	"github.com/reuien/aetherflow/internal/aigateway"
	"github.com/reuien/aetherflow/internal/workflow"
	"io"
	"strings"
	"testing"
)

type fakeStream struct {
	chunks []aigateway.StreamChunk
	err    error
	closed bool
}

func (s *fakeStream) Recv(context.Context) (aigateway.StreamChunk, error) {
	if len(s.chunks) == 0 {
		return aigateway.StreamChunk{}, s.err
	}
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c, nil
}
func (s *fakeStream) Close() error { s.closed = true; return nil }

type streamProvider struct{ s *fakeStream }

func (p streamProvider) Name() string { return "fake" }
func (p streamProvider) Generate(context.Context, aigateway.GenerateRequest) (aigateway.GenerateResponse, error) {
	return aigateway.GenerateResponse{Content: "fallback"}, nil
}
func (p streamProvider) Stream(context.Context, aigateway.GenerateRequest) (aigateway.Stream, error) {
	return p.s, nil
}
func TestGatewayStreamCompletionAndFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "truncated"}[fail], func(t *testing.T) {
			s := &fakeStream{chunks: []aigateway.StreamChunk{{Delta: "hello"}}, err: io.ErrUnexpectedEOF}
			if !fail {
				s.chunks = append(s.chunks, aigateway.StreamChunk{Done: true, Usage: aigateway.Usage{OutputTokens: 3}})
			}
			gateway, _ := aigateway.New("fake")
			_ = gateway.Register(streamProvider{s})
			adapter, _ := NewGatewayExecutor(gateway)
			var deltas strings.Builder
			result, err := adapter.Execute(context.Background(), Request{Node: workflow.Node{Type: workflow.NodeTypeLLM, Prompt: "hi"}, OnDelta: func(d string) { deltas.WriteString(d) }})
			if !s.closed || deltas.String() != "hello" {
				t.Fatalf("closed=%v delta=%s", s.closed, deltas.String())
			}
			if fail {
				if !errors.Is(err, io.ErrUnexpectedEOF) || result.Output != nil {
					t.Fatalf("result=%+v err=%v", result, err)
				}
			} else if err != nil || result.Output != "hello" || result.Usage.OutputTokens != 3 {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}
func TestGatewayStreamCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &fakeStream{}
	g, _ := aigateway.New("fake")
	_ = g.Register(streamProvider{s})
	e, _ := NewGatewayExecutor(g)
	_, err := e.generateStream(ctx, aigateway.GenerateRequest{}, func(string) {})
	if !errors.Is(err, context.Canceled) || !s.closed {
		t.Fatalf("err=%v closed=%v", err, s.closed)
	}
}

type generateOnlyProvider struct{}

func (generateOnlyProvider) Name() string { return "fallback" }
func (generateOnlyProvider) Generate(context.Context, aigateway.GenerateRequest) (aigateway.GenerateResponse, error) {
	return aigateway.GenerateResponse{Content: "fallback"}, nil
}
func TestGatewayUnsupportedStreamFallsBack(t *testing.T) {
	g, _ := aigateway.New("fallback")
	_ = g.Register(generateOnlyProvider{})
	e, _ := NewGatewayExecutor(g)
	r, err := e.generateStream(context.Background(), aigateway.GenerateRequest{}, func(string) { t.Fatal("unexpected delta") })
	if err != nil || r.Content != "fallback" {
		t.Fatalf("result=%+v err=%v", r, err)
	}
}

func TestDeepSeekTruncatedStreamIsNotSuccess(t *testing.T) {
	s := &deepSeekStream{reader: bufio.NewReader(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n")), closer: func() error { return nil }}
	chunk, err := s.Recv(context.Background())
	if err != nil || chunk.Delta != "partial" {
		t.Fatalf("chunk=%+v err=%v", chunk, err)
	}
	_, err = s.Recv(context.Background())
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated stream err=%v", err)
	}
}
