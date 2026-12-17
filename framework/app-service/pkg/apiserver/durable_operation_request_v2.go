package apiserver

import (
	"strings"

	"github.com/emicklei/go-restful/v3"
	"github.com/google/uuid"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
)

// stampDurableOperationRequest returns the annotations plus the request ID it
// stamped. The Runner copies that ID into Status.OpID when it consumes the
// TriggerOp (see runner.stampTriggerOperation), so handlers can hand it back
// to the caller as the operation identity before the first Reconcile lands.
//
// The ID is the caller's when req carries a UUID in the
// X-Operation-Request-Id header, and a fresh one otherwise. A caller that
// chooses the ID knows it before it sends: when the answer is lost after the
// AM was written (a timeout, a cut connection), it can still find its
// operation on the AM's annotation, Status.OpID or Status.OpRecords and tell
// "accepted" from "never applied" instead of guessing. Pass a nil req where
// one request stamps several AMs, so they never share an ID.
func stampDurableOperationRequest(annotations map[string]string, req *restful.Request) (map[string]string, string) {
	if annotations == nil {
		annotations = make(map[string]string)
	}
	// Never carry credentials from a legacy operation into a new request.
	delete(annotations, api.AppTokenKey)
	requestID := callerOperationRequestID(req)
	if requestID == "" {
		requestID = uuid.NewString()
	}
	annotations[domain.AnnotationOperationRequestID] = requestID
	return annotations, requestID
}

// callerOperationRequestID is the request ID the caller chose, in canonical
// form, or "" when it chose none or sent something that is not a UUID.
func callerOperationRequestID(req *restful.Request) string {
	if req == nil || req.Request == nil {
		return ""
	}
	raw := strings.TrimSpace(req.Request.Header.Get(constants.OperationRequestIDHeader))
	if raw == "" {
		return ""
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return ""
	}
	return id.String()
}
