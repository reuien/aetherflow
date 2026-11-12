package executor

import "context"

type deltaObserverKey struct{}

// DeltaObserver receives provisional text for one node attempt. Implementations must not block.
type DeltaObserver func(nodeID string, attempt int, delta string)

func WithDeltaObserver(ctx context.Context, observer DeltaObserver) context.Context {
	return context.WithValue(ctx, deltaObserverKey{}, observer)
}
func ObserveDelta(ctx context.Context, nodeID string, attempt int, delta string) {
	if observer, ok := ctx.Value(deltaObserverKey{}).(DeltaObserver); ok && observer != nil {
		observer(nodeID, attempt, delta)
	}
}
func HasDeltaObserver(ctx context.Context) bool {
	observer, _ := ctx.Value(deltaObserverKey{}).(DeltaObserver)
	return observer != nil
}
