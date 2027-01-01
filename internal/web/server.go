// Package web: HTTP-Server, JSON-API und die eingebettete Oberfläche.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"hotelmail/internal/archive"
	"hotelmail/internal/auth"
	"hotelmail/internal/imapx"
	"hotelmail/internal/secret"
	"hotelmail/internal/store"
	"hotelmail/internal/update"
)

//go:embed static
var staticFS embed.FS

type Config struct {
	Service  ServiceControl // Windows-Dienst (nil = nicht verfügbar)
	Shutdown func()         // Server beenden (ohne Neustart), z. B. wenn der Dienst übernimmt

	SecureCookies bool          // false nur für lokale Entwicklung ohne HTTPS
	TrustProxy    bool          // X-Forwarded-For/X-Real-IP vom Reverse-Proxy übernehmen
	SessionIdle   time.Duration // Abmeldung nach Inaktivität
	SessionMax    time.Duration // maximale Sitzungsdauer
	AllowInsecure bool          // unverschlüsselte IMAP/SMTP-Verbindungen erlauben
	SyncLocked    bool          // Abgleich-Intervall über HM_SYNC_INTERVAL fest vorgegeben
	// ForcePasswordLogin (HM_PASSWORD_LOGIN=1): Passwort-Anmeldung immer erlauben –
	// Notzugang, falls Authelia ausfällt.
	ForcePasswordLogin bool
	Update             UpdateOptions
}

type Server struct {
	cfg      Config
	st       *store.Store
	box      *secret.Box
	pool     *imapx.Pool
	syncer   *imapx.Syncer
	log      *slog.Logger
	ipLim    *auth.Limiter
	userLim  *auth.Limiter
	pinLim   *auth.Limiter // falsche PINs je Benutzer
	cache    *msgCache
	presence presence
	lst      *Listener
	tlsm     *TLSManager

	oidc      oidcState
	setupMu   sync.Mutex
	setupCode string // Ersteinrichtung im Browser, solange gesetzt
	upd       updateState
	verify    verifyState // Prüfung des Mail-Archivs
	ai        aiState     // KI-Assistent (Warteschlange, Webseite)
	auto      autoState   // automatische Antworten
}

func New(cfg Config, st *store.Store, box *secret.Box, pool *imapx.Pool, syncer *imapx.Syncer, log *slog.Logger) *Server {
	if cfg.SessionIdle == 0 {
		cfg.SessionIdle = 10 * time.Hour
	}
	if pool != nil && syncer != nil && pool.Guard == nil {
		pool.Guard = syncer.Guard // Pause nach abgelehnter Anmeldung gilt auch beim Öffnen von Mails
	}
	if cfg.SessionMax == 0 {
		cfg.SessionMax = 7 * 24 * time.Hour
	}
	s := &Server{
		cfg: cfg, st: st, box: box, pool: pool, syncer: syncer, log: log,
		ipLim:   auth.NewLimiter(20, 15*time.Minute),
		userLim: auth.NewLimiter(8, 15*time.Minute),
		pinLim:  auth.NewLimiter(5, 15*time.Minute),
		cache:   newMsgCache(64 << 20),
	}
	s.ipLim.Escalate = true // Adressen: Sperre verdoppelt sich bei Wiederholung
	s.oidc.pending = map[string]pendingLogin{}
	s.ai.wake = make(chan struct{}, 1)
	repo := cfg.Update.Repo
	if repo == "" {
		repo = update.DefaultRepo
	}
	s.upd.client = &update.Client{Repo: repo, APIBase: cfg.Update.API}
	s.loadSenderList(context.Background())
	if syncer != nil {
		syncer.OnNewMail = s.queueAutoReplies
	}
	return s
}

func (s *Server) cookieName() string {
	if s.cfg.SecureCookies {
		return "__Host-hm_session" // __Host-: nur HTTPS, nur diese Domain, Pfad "/"
	}
	return "hm_session"
}

type ctxKey int

const userKey ctxKey = 1

func userFrom(r *http.Request) *store.User { return r.Context().Value(userKey).(*store.User) }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(staticFS, "static")
	files := http.FileServer(http.FS(sub))
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") { // keine Verzeichnislisten
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFileFS(w, r, sub, "index.html")
	})

	mux.HandleFunc("GET "+connectPath, s.handleConnect)
	mux.HandleFunc("GET "+connectCertPath, s.handleConnectCert)
	mux.HandleFunc("GET /manifest.webmanifest", s.handleManifest)
	mux.HandleFunc("GET /sw.js", serviceWorker(sub))
	mux.HandleFunc("GET /favicon.ico", rootIcon(sub, "favicon.ico"))
	mux.HandleFunc("GET /apple-touch-icon.png", rootIcon(sub, "apple-touch-icon.png"))
	mux.HandleFunc("GET /apple-touch-icon-precomposed.png", rootIcon(sub, "apple-touch-icon.png"))
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/login/users", s.handlePINUsers)
	mux.HandleFunc("POST /api/login/pin", s.handlePINLogin)
	mux.HandleFunc("GET /api/oidc/start", s.handleOIDCStart)
	mux.HandleFunc("GET "+oidcCallback, s.handleOIDCCallback)
	mux.HandleFunc("POST /api/setup", s.handleSetup)
	mux.HandleFunc("GET /api/brand/logo", s.handleLogo)
	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.requireUser(h)) }
	admin := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.requireUser(s.requireAdmin(h))) }

	api("POST /api/logout", s.handleLogout)
	api("GET /api/me", s.handleMe)
	api("GET /api/session", s.handleSession)
	api("GET /api/my/accounts", s.handleMyAccounts)
	api("POST /api/my/accounts", s.handleSaveMyAccount)
	api("POST /api/my/accounts/test", s.handleTestMyAccount)
	api("DELETE /api/my/accounts/{id}", s.handleDeleteMyAccount)
	api("POST /api/ping", s.handlePing)
	api("POST /api/idle", s.handleOwnIdle)
	api("GET /api/accounts/{id}/folders", s.handleFolders)
	api("GET /api/accounts/{id}/changes", s.handleChanges)
	api("GET /api/notify", s.handleNotify)
	api("GET /api/folders/{id}/messages", s.handleFolderMessages)
	api("POST /api/folders/{id}/read-all", s.handleFolderReadAll)
	api("POST /api/folders/{id}/rename", s.handleRenameFolder)
	api("POST /api/folders/{id}/delete", s.handleDeleteFolder)
	api("POST /api/accounts/{id}/folders", s.handleCreateFolder)
	api("GET /api/search", s.handleSearch)
	api("GET /api/messages/{id}", s.handleMessage)
	api("GET /api/messages/{id}/body", s.handleMessageBody)
	api("GET /api/messages/{id}/attachments/{idx}", s.handleAttachment)
	api("GET /api/messages/{id}/drucken", s.handlePrint)
	api("POST /api/messages/{id}/flag", s.handleFlag)
	api("POST /api/messages/{id}/move", s.handleMove)
	api("POST /api/messages/{id}/delete", s.handleDelete)
	api("POST /api/send", s.handleSend)
	api("POST /api/drafts", s.handleSaveDraft)
	api("POST /api/drafts/delete", s.handleDeleteDraft)
	api("GET /api/messages/{id}/draft", s.handleOpenDraft)
	api("GET /api/accounts/{id}/archive", s.handleArchiveList)
	api("GET /api/archive/{id}", s.handleArchiveEntry)
	api("GET /api/archive/{id}/body", s.handleArchiveBody)
	api("GET /api/archive/{id}/attachments/{idx}", s.handleArchiveAttachment)
	api("GET /api/archive/{id}/eml", s.handleArchiveEML)
	api("POST /api/archive/{id}/restore", s.handleArchiveRestore)
	api("GET /api/identities", s.handleIdentities)
	api("GET /api/identities/{id}/preview", s.handleIdentityPreview)
	api("GET /api/identities/{id}/signature", s.handleIdentitySignature)
	api("POST /api/sync", s.handleSyncNow)
	api("GET /api/users", s.handleUsers)
	api("POST /api/profile", s.handleProfile)
	api("POST /api/profile/avatar", s.handleSetAvatar)
	api("POST /api/profile/avatar/delete", s.handleDeleteAvatar)
	api("GET /api/users/{id}/avatar", s.handleAvatar)
	api("GET /api/messages/{id}/team", s.handleTeam)
	api("POST /api/messages/{id}/comments", s.handleAddComment)
	api("DELETE /api/comments/{id}", s.handleDeleteComment)
	api("POST /api/messages/{id}/assign", s.handleAssign)
	api("POST /api/messages/{id}/presence", s.handlePresence)
	api("GET /api/forme", s.handleForMe)
	api("GET /api/important", s.handleImportant)
	api("GET /api/messages/{id}/thread", s.handleThread)
	api("GET /api/messages/{id}/ai", s.handleMessageAI)
	api("POST /api/messages/{id}/ai", s.handleRequestAI)
	api("POST /api/messages/{id}/ai/block", s.handleAIBlock)
	api("GET /api/facts", s.handleFacts)
	api("GET /api/messages/{id}/forward", s.handleForward)
	api("GET /api/about", s.handleAbout)
	api("POST /api/messages/{id}/priority", s.handlePriority)
	api("GET /api/counts", s.handleCounts)
	api("GET /api/templates", s.handleTemplates)
	api("POST /api/templates", s.handleSaveTemplate)
	api("DELETE /api/templates/{id}", s.handleDeleteTemplate)
	api("POST /api/templates/{id}/used", s.handleTemplateUsed)
	api("GET /api/autoreplies", s.handleAutoReplies)
	api("POST /api/autoreplies", s.handleSaveAutoReply)
	api("DELETE /api/autoreplies/{id}", s.handleDeleteAutoReply)
	api("GET /api/accounts/{id}/autoreply", s.handleAutoReplyStatus)
	api("GET /api/safesenders", s.handleSafeSenders)
	api("POST /api/safesenders", s.handleAddSafeSender)
	api("DELETE /api/safesenders/{id}", s.handleDeleteSafeSender)
	api("POST /api/password", s.handleOwnPassword)
	api("POST /api/pin", s.handleOwnPIN)
	api("POST /api/theme", s.handleSaveTheme)
	api("GET /api/rules", s.handleRules)
	api("POST /api/rules", s.handleSaveRule)
	api("POST /api/rules/preview", s.handleRulePreview)
	api("DELETE /api/rules/{id}", s.handleDeleteRule)
	api("POST /api/rules/{id}/move", s.handleMoveRule)
	api("POST /api/rules/{id}/run", s.handleRunRule)
	admin("GET /api/admin/users", s.handleAdminUsers)
	admin("POST /api/admin/users", s.handleCreateUser)
	admin("POST /api/admin/users/{id}", s.handleUpdateUser)
	admin("POST /api/admin/users/{id}/password", s.handleResetPassword)
	admin("POST /api/admin/users/{id}/pin", s.handleAdminPIN)
	admin("GET /api/admin/locallogin", s.handleLocalLoginSettings)
	admin("POST /api/admin/locallogin", s.handleSaveLocalLogin)
	admin("GET /api/admin/accounts", s.handleAdminAccounts)
	admin("POST /api/admin/accounts", s.handleSaveAccount)
	admin("POST /api/admin/accounts/test", s.handleTestAccount)
	admin("DELETE /api/admin/accounts/{id}", s.handleDeleteAccount)
	admin("GET /api/admin/system", s.handleSystem)
	admin("GET /api/admin/dienst", s.handleServiceStatus)
	admin("POST /api/admin/dienst/einrichten", s.handleServiceInstall)
	admin("GET /api/admin/tls", s.handleTLS)
	admin("POST /api/admin/tls", s.handleSaveTLS)
	admin("GET /api/admin/tls/zertifikat", s.handleTLSCert)
	admin("GET /api/admin/update", s.handleUpdateStatus)
	admin("POST /api/admin/update/check", s.handleUpdateCheck)
	admin("POST /api/admin/update/settings", s.handleUpdateSettings)
	admin("POST /api/admin/update/install", s.handleUpdateInstall)
	admin("POST /api/admin/system", s.handleSaveSystem)
	admin("POST /api/admin/brand", s.handleSaveBrand)
	admin("POST /api/admin/brand/logo", s.handleUploadLogo)
	admin("DELETE /api/admin/brand/logo", s.handleDeleteLogo)
	admin("GET /api/admin/signature", s.handleCompanySignature)
	admin("POST /api/admin/signature", s.handleSaveCompanySignature)
	admin("GET /api/admin/signature/preview", s.handleCompanySignaturePreview)
	admin("POST /api/admin/ownaccounts", s.handleSaveOwnAccountsPolicy)
	admin("GET /api/admin/users/{id}/accounts", s.handleUserAccounts)
	admin("GET /api/admin/accounts/{id}/users", s.handleAccountUsers)
	admin("GET /api/admin/idle", s.handleCompanyIdle)
	admin("POST /api/admin/idle", s.handleSaveCompanyIdle)
	admin("GET /api/admin/oidc", s.handleOIDCSettings)
	admin("POST /api/admin/oidc", s.handleSaveOIDC)
	admin("POST /api/admin/oidc/test", s.handleTestOIDC)
	admin("POST /api/admin/users/{id}/unlink", s.handleUnlinkOIDC)
	admin("GET /api/admin/senderlist", s.handleSenderList)
	admin("POST /api/admin/senderlist", s.handleSaveSenderList)
	admin("POST /api/admin/senderlist/check", s.handleCheckSender)
	admin("GET /api/admin/archive", s.handleAdminArchive)
	admin("GET /api/admin/ai", s.handleAISettings)
	admin("POST /api/admin/ai", s.handleSaveAI)
	admin("POST /api/admin/ai/test", s.handleTestAI)
	admin("POST /api/admin/ai/site", s.handleCrawlSite)
	admin("POST /api/admin/facts", s.handleSaveFact)
	admin("DELETE /api/admin/facts/{id}", s.handleDeleteFact)
	admin("POST /api/admin/archive/verify", s.handleArchiveVerify)
	admin("GET /api/admin/archive/export", s.handleArchiveExport)
	admin("POST /api/identities", s.handleSaveIdentity)
	admin("DELETE /api/identities/{id}", s.handleDeleteIdentity)

	return s.recoverer(s.securityHeaders(s.csrf(mux)))
}

// --- Middleware ----------------------------------------------------------------

// style-src-attr erlaubt nur style="…"-Attribute (für den Signatur-Editor), keine
// <style>-Blöcke und keinerlei Skripte. Mail-Inhalte laufen ohnehin in einem
// eigenen Dokument mit eigener, strengerer CSP.
const appCSP = "default-src 'self'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; img-src 'self' data: https:; frame-src 'self'; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", appCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Permitted-Cross-Domain-Policies", "none")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if s.hsts(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// csrf: Ändernde Anfragen müssen den Header X-Requested-With tragen (kann eine
// fremde Webseite ohne CORS-Freigabe nicht setzen) und – falls vorhanden – vom
// eigenen Origin kommen. Zusätzlich ist das Cookie SameSite=Strict.
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if r.Header.Get("X-Requested-With") != "hotelmail" {
				httpError(w, http.StatusForbidden, "CSRF-Prüfung fehlgeschlagen")
				return
			}
			if o := r.Header.Get("Origin"); o != "" && !s.sameOrigin(o, r) {
				httpError(w, http.StatusForbidden, "fremder Origin")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) sameOrigin(origin string, r *http.Request) bool {
	o := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
	if strings.EqualFold(o, r.Host) {
		return true
	}
	// Host-Angabe des Reverse-Proxys nur, wenn ihm vertraut wird
	fh := r.Header.Get("X-Forwarded-Host")
	return fh != "" && s.cfg.TrustProxy && s.fromProxy(r) && strings.EqualFold(o, fh)
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic", "err", v, "path", r.URL.Path, "stack", string(debug.Stack()))
				httpError(w, http.StatusInternalServerError, "interner Fehler")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(s.cookieName())
		if err != nil {
			httpError(w, http.StatusUnauthorized, "nicht angemeldet")
			return
		}
		// Abfragen im Hintergrund (neue Mails, Zähler) verlängern die Sitzung nicht
		touch := r.Header.Get("X-HM-Background") != "1"
		u, err := s.st.SessionUser(r.Context(), c.Value, s.idleDuration(r.Context()), s.cfg.SessionMax, touch)
		if err != nil {
			s.clearCookie(w)
			httpError(w, http.StatusUnauthorized, "Sitzung abgelaufen")
			return
		}
		// Mit PIN begonnene Sitzungen gelten nur im Hotelnetz
		if u.SessionLocal && !s.localSessionValid(r, u) {
			s.st.DeleteSession(r.Context(), c.Value)
			s.st.Audit(r.Context(), u.ID, "session.pin.outside", "", s.clientIP(r))
			s.clearCookie(w)
			httpError(w, http.StatusUnauthorized, "Sitzung abgelaufen")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !userFrom(r).IsAdmin() {
			httpError(w, http.StatusForbidden, "nur für Administratoren")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hsts: Browser auf HTTPS festlegen – aber nicht beim selbst erzeugten
// Zertifikat (würde es einmal erneuert, kämen die Kollegen nicht mehr an der
// Warnung vorbei) und nicht über reines http:// am Rechner selbst.
func (s *Server) hsts(r *http.Request) bool {
	if !s.cfg.SecureCookies {
		return false
	}
	if r.TLS != nil {
		return !s.tlsm.SelfSigned()
	}
	return s.cfg.TrustProxy // HTTPS macht der Reverse-Proxy
}

// clientIP: Adresse des Besuchers (für Login-Sperren und Protokoll). Angaben eines
// Reverse-Proxys (HM_TRUST_PROXY) zählen nur, wenn die Verbindung selbst aus dem
// internen Netz kommt – sonst könnte jemand, der HotelMail direkt erreicht, mit
// einem selbst gesetzten X-Real-IP bei jedem Versuch eine neue Adresse vortäuschen
// und so die Sperre nach Fehlversuchen umgehen.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !s.cfg.TrustProxy || !s.fromProxy(r) {
		return host
	}
	if ip, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("X-Real-IP"))); err == nil {
		return ip.Unmap().String()
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		if ip, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			return ip.Unmap().String()
		}
	}
	return host
}

// fromProxy: kommt die Verbindung selbst aus dem internen Netz (also vom Reverse-Proxy)?
func (s *Server) fromProxy(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	return err == nil && internalAddr(peer)
}

// authFailed zählt einen Fehlversuch für Adresse und Zugang und schreibt eine
// Zeile ins Server-Protokoll – im festen Format, damit z. B. fail2ban oder
// CrowdSec die Adresse auch an der Firewall sperren können:
//
//	level=WARN msg="HotelMail: Anmeldung fehlgeschlagen" art=passwort ip=203.0.113.7 zugang=anna
func (s *Server) authFailed(r *http.Request, kind, ip, who string, userLim *auth.Limiter, userKey string) {
	blocked, d := s.ipLim.Fail(ip)
	if userLim != nil {
		if b, ud := userLim.Fail(userKey); b && ud > d {
			blocked, d = true, ud
		}
	}
	if len(who) > 64 {
		who = who[:64]
	}
	s.log.Warn("HotelMail: Anmeldung fehlgeschlagen", "art", kind, "ip", ip, "zugang", who)
	if blocked {
		s.log.Warn("HotelMail: Anmeldung gesperrt", "art", kind, "ip", ip, "zugang", who, "dauer", d.Round(time.Minute).String())
	}
}

// --- Hilfsfunktionen -----------------------------------------------------------

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("Content-Type muss application/json sein")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// internalError protokolliert den Fehler, gibt dem Browser aber keine Details.
func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("Anfrage fehlgeschlagen", "path", r.URL.Path, "err", err)
	httpError(w, http.StatusInternalServerError, "Aktion fehlgeschlagen – Details im Server-Protokoll")
}

// archive: das Mail-Archiv (nil, wenn nicht eingerichtet – z. B. in Tests).
func (s *Server) archive() *archive.Archive {
	if s.syncer == nil {
		return nil
	}
	return s.syncer.Archive
}
