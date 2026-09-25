package aigateway

import (
	"context"
	"errors"
)

var ErrStreamingUnsupported = errors.New("ai gateway streaming is not supported")

// StreamChunk is one incremental model response. The final chunk may contain
// usage information even when Delta is empty.
type StreamChunk struct {
	Provider string
	Model    string
	Delta    string
	Usage    Usage
	Done     bool
}

// Stream reads provider output incrementally and must be closed by its owner.
type Stream interface {
	Recv(context.Context) (StreamChunk, error)
	Close() error
}

type StreamingProvider interface {
	Provider
	Stream(context.Context, GenerateRequest) (Stream, error)
}

func (gateway *Gateway) Stream(ctx context.Context, request GenerateRequest) (Stream, error) {
	if gateway == nil {
		return nil, ErrProviderRequired
	}
	provider, err := gateway.registry.Get(gateway.defaultProvider)
	if err != nil {
		return nil, err
	}
	streamingProvider, ok := provider.(StreamingProvider)
	if !ok {
		return nil, ErrStreamingUnsupported
	}
	return streamingProvider.Stream(ctx, request)
}
