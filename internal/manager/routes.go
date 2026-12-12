package manager

import "net/http"

func (m *Manager) buildRoutes() {
	m.mux = http.NewServeMux()
	m.authRoutes()
	m.oidcRoutes()
	m.resourceRoutes()
	m.configRoutes()
	m.certRoutes()
	m.insightRoutes()
	m.fileRoutes()
	m.backupRoutes()
	m.notifyRoutes()
	m.settingsRoutes()
	m.importRoutes()
	m.miscRoutes()
	m.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeAPIError(w, errMissing) })
}
