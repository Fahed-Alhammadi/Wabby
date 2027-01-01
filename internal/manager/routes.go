package manager

import "net/http"

func (m *Manager) buildRoutes() {
	m.mux = http.NewServeMux()
	m.authRoutes()
	m.passkeyRoutes()
	m.oidcRoutes()
	m.resourceRoutes()
	m.ipListRoutes()
	m.customRuleRoutes()
	m.configRoutes()
	m.certRoutes()
	m.dnsRoutes()
	m.insightRoutes()
	m.topRoutes()
	m.cacheRoutes()
	m.fileRoutes()
	m.backupRoutes()
	m.visitorRoutes()
	m.signInAppRoutes()
	m.notifyRoutes()
	m.settingsRoutes()
	m.accessRoutes()
	m.miscRoutes()
	m.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeAPIError(w, errMissing) })
}
