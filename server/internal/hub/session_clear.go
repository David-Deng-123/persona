package hub

import (
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

func (h *Hub) clearSession(w http.ResponseWriter, r *http.Request, m *Machine) {
	if principalOf(r.Context()).Role != roleFull {
		writeErr(w, http.StatusForbidden, i18n.Err("rpc-errors.clear_forbidden"))
		return
	}
	body, ok := optionalObject(w, r, 4<<10)
	if !ok {
		return
	}
	if len(body) != 0 {
		writeErr(w, http.StatusBadRequest, i18n.Err("rpc-errors.clear_bad_request"))
		return
	}
	p := nodeproto.SessionClearParams{SessionID: r.PathValue("sid")}
	if row, ok := m.session(p.SessionID); ok {
		if row.Assistant || row.Archived || m.isAssistant(row) || row.ReadOnlyReason != "" {
			writeErrCode(w, http.StatusConflict, proto.CodeClearUnsupported, i18n.Err("rpc-errors.clear_unsupported"))
			return
		}
		if row.TitleManual || row.TitleSource == proto.TitleSourceManual {
			p.Title = row.Title
		}
	}
	out, ok := h.callNode(w, r, m, nodeproto.MethodSessionClear, p, 7*time.Minute, "rpc-errors.node_outdated", nil)
	if ok {
		writeRawJSON(w, out)
	}
}
