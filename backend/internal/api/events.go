package api

import (
	"context"
	"encoding/json"
	"net/http"

	"nwbd-dev-workstation/internal/store"
)

// emitEvent 记录一条领域事件。事件写失败只记日志，不影响主流程。
func (a *API) emitEvent(r *http.Request, typ, aggregateType, aggregateID, projectID string, payload map[string]any) {
	actorType, actorID := "system", ""
	if user := currentUser(r); user != nil {
		actorType, actorID = "human", user.ID
	}
	a.emit(actorType, actorID, typ, aggregateType, aggregateID, projectID, payload)
}

// emitSystemEvent 以系统身份记录事件（审批消费者、合同同步等）。
func (a *API) emitSystemEvent(ctx context.Context, typ, aggregateType, aggregateID, projectID string, payload map[string]any) {
	a.emitWithContext(ctx, "system", "", typ, aggregateType, aggregateID, projectID, payload)
}

func (a *API) emit(actorType, actorID, typ, aggregateType, aggregateID, projectID string, payload map[string]any) {
	a.emitWithContext(context.Background(), actorType, actorID, typ, aggregateType, aggregateID, projectID, payload)
}

func (a *API) emitWithContext(
	ctx context.Context, actorType, actorID, typ, aggregateType, aggregateID, projectID string,
	payload map[string]any,
) {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte("{}")
	}
	if err := a.store.EmitEvent(ctx, store.EventInput{
		Type:          typ,
		AggregateType: aggregateType,
		AggregateID:   aggregateID,
		ProjectID:     projectID,
		ActorType:     actorType,
		ActorID:       actorID,
		Payload:       raw,
	}); err != nil {
		a.log.Warn("写入领域事件失败", "type", typ, "aggregate", aggregateID, "error", err)
	}
}
