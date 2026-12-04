package api

import "net/http"

// Account-scoped voice routes (/v1/account/voices*) authenticated by the ak-
// account-admin key. These are the management surface used by the portal.
//
// They share the same handler cores as the sk- business routes in voices.go; the
// only difference is the auth realm and that the identity carries no sub_owner
// (the whole account is one owner for portal-managed voices). Visibility
// promotion stays on the admin-gated sk- route and is not exposed here.

func (s *Server) handleAccountVoicesList(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceAccount(w, r)
	if !ok {
		return
	}
	s.listVoices(w, r, id)
}

func (s *Server) handleAccountVoicesCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceAccount(w, r)
	if !ok {
		return
	}
	s.createVoice(w, r, id)
}

func (s *Server) handleAccountVoicesDesign(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeVoiceAccount(w, r); !ok {
		return
	}
	s.designVoices(w, r)
}

func (s *Server) handleAccountVoiceGet(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceAccount(w, r)
	if !ok {
		return
	}
	s.getVoice(w, r, id)
}

func (s *Server) handleAccountVoicePatch(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceAccount(w, r)
	if !ok {
		return
	}
	s.patchVoice(w, r, id)
}

func (s *Server) handleAccountVoiceDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceAccount(w, r)
	if !ok {
		return
	}
	s.deleteVoice(w, r, id)
}

// handleAccountSystemVoicesList proxies vendor system/public voice catalogs for
// the portal System Voices tab. Optional ?vendor= filters to one vendor;
// otherwise all configured clone-target vendors are listed (partial failures
// surface in the errors map without failing the whole response).
func (s *Server) handleAccountSystemVoicesList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeVoiceAccount(w, r); !ok {
		return
	}
	s.listSystemVoices(w, r)
}
