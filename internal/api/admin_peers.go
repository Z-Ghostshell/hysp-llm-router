package api

import (
	"encoding/json"
	"net/http"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/peersync"
)

// handleAdminPeers reports the cross-instance usage exchange: which peers are
// reporting, when each was last heard from, and how far the shared-quota lag has
// pulled the local admission ceiling below the configured limits.
//
// It answers even when the exchange is off, because "no peers" is the thing an
// operator most often needs to confirm.
func (s *Server) handleAdminPeers(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	status := peersync.FleetStatus{Peers: []peersync.PeerStatus{}}
	if s.peers != nil {
		status = s.peers.Status()
	}
	if status.InstanceID == "" {
		status.InstanceID = s.cfg.InstanceID("")
	}
	if status.LimitScale == 0 {
		status.LimitScale = 1
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(status)
}
