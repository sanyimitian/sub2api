package routes

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newSupportTestRouter(t *testing.T) (*gin.Engine, sqlmock.Sqlmock, *miniredis.Miniredis) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	mock.ExpectQuery("SELECT a.id FROM support_images").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	store := service.NewSupportService(db, &config.Config{}, repository.NewSupportPresenceCache(client))
	t.Cleanup(store.Stop)
	t.Cleanup(func() { require.NoError(t, mock.ExpectationsWereMet()) })
	// Let the startup image cleanup finish before setting request expectations.
	require.Eventually(t, func() bool { return mock.ExpectationsWereMet() == nil }, time.Second, time.Millisecond)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	v1 := router.Group("/api/v1")
	h := &handler.Handlers{Admin: &handler.AdminHandlers{}, Support: handler.NewSupportHandler(store, client)}
	user := func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) }
	admin := func(c *gin.Context) {
		if c.GetHeader("X-Test-Role") != "admin" {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 99})
		c.Set(middleware.ContextKeyAuthEmail, "agent99@example.com")
	}
	next := func(c *gin.Context) { c.Next() }
	RegisterUserRoutes(v1, h, user, next, nil, nil)
	RegisterAdminRoutes(v1, h, admin, next, next, nil, nil)
	return router, mock, server
}

func TestSupportPresenceRoutes(t *testing.T) {
	router, mock, server := newSupportTestRouter(t)
	get := func(path, role string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/"+path, nil)
		req.Header.Set("X-Test-Role", role)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		return w
	}
	const path = "admin/support/conversations/7/presence"
	get("support/conversations/7/presence", "user", http.StatusNotFound)
	get(path, "user", http.StatusForbidden)
	counts := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"count", "latest"}).AddRow(0, 0)
	}
	mock.ExpectQuery("SELECT COUNT").WithArgs(7).WillReturnRows(counts())
	get("support/unread", "user", http.StatusOK)
	mock.ExpectQuery("SELECT COUNT").WillReturnRows(counts())
	get("admin/support/unread?heartbeat=1", "admin", http.StatusOK)
	require.Empty(t, server.Keys())

	mock.ExpectQuery("SELECT COUNT").WithArgs(7).WillReturnRows(counts())
	get("support/unread?heartbeat=1&user=8", "user", http.StatusOK)
	require.Len(t, server.Keys(), 1)
	for _, status := range []string{"true", "false"} {
		mock.ExpectQuery("SELECT EXISTS.*support_conversations").WithArgs(7).
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		w := get(path, "admin", http.StatusOK)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		require.JSONEq(t, `{"code":0,"message":"success","data":{"online":`+status+`}}`, w.Body.String())
		server.FastForward(3 * time.Minute)
	}
}

func TestSupportReplyAuthorOnlyOnAdminHistory(t *testing.T) {
	router, mock, _ := newSupportTestRouter(t)
	read := func(path, role string) []map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/"+path, nil)
		req.Header.Set("X-Test-Role", role)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		var result struct {
			Data struct{ Items []map[string]any }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		return result.Data.Items
	}
	now := time.Now()
	columns := []string{"id", "from_admin", "text", "has_image", "image_id", "created_at"}
	mock.ExpectQuery("SELECT m.id.*m.created_at FROM support_messages m LEFT JOIN support_images a ON a.id=m.image_id WHERE").
		WithArgs(7, 0, 0).WillReturnRows(sqlmock.NewRows(columns).AddRow(15, true, "reply", false, "", now))
	customer := read("support/messages?admin=true&include_sender=1", "user")
	require.Len(t, customer, 1)
	require.Len(t, customer[0], len(columns))
	require.NotContains(t, customer[0], "admin_sender")
	require.Equal(t, "reply", customer[0]["text"])

	rows := sqlmock.NewRows(append(columns, "sender_id", "email")).
		AddRow(14, false, "question", false, "", now, 7, "").
		AddRow(15, true, "reply", false, "", now, 99, "agent99@example.com").
		AddRow(16, true, "", true, "photo", now, 98, "agent98@example.com").
		AddRow(17, true, "old", false, "", now, 97, "").
		AddRow(18, true, "deleted", false, "", now, 0, "")
	mock.ExpectQuery("SELECT m.id.*LEFT JOIN users sender ON m.from_admin AND sender.id=m.sender_id AND sender.deleted_at IS NULL").
		WithArgs(7, 0, 13).WillReturnRows(rows)
	admin := read("admin/support/conversations/7/messages?after=13", "admin")
	require.Len(t, admin, 5)
	require.NotContains(t, admin[0], "admin_sender")
	require.Equal(t, map[string]any{"id": float64(99), "email": "agent99@example.com"}, admin[1]["admin_sender"])
	require.Equal(t, map[string]any{"id": float64(98), "email": "agent98@example.com"}, admin[2]["admin_sender"])
	require.Equal(t, map[string]any{"id": float64(97)}, admin[3]["admin_sender"])
	require.NotContains(t, admin[4], "admin_sender")
}

func TestSupportReplyAuthorOnSendAndRetry(t *testing.T) {
	router, mock, _ := newSupportTestRouter(t)
	const id = "00000000-0000-4000-8000-000000000001"
	const body = `{"text":"reply","request_id":"` + id + `","admin_sender":{"id":12,"email":"other@example.com"}}`
	for _, retry := range []bool{false, true} {
		mock.ExpectBegin()
		mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
		existing := mock.ExpectQuery("SELECT id,fingerprint").WithArgs(7, id)
		if retry {
			fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte("99:true:reply\x00")))
			existing.WillReturnRows(sqlmock.NewRows([]string{"id", "fingerprint"}).AddRow(15, fingerprint))
			mock.ExpectQuery("SELECT m.id").WithArgs(15).WillReturnRows(sqlmock.NewRows([]string{"id", "from_admin", "text", "has_image", "image_id", "created_at"}).AddRow(15, true, "reply", false, "", time.Now()))
			mock.ExpectRollback()
		} else {
			existing.WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery("SELECT EXISTS.*users").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
			mock.ExpectExec("INSERT INTO support_conversations").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("INSERT INTO support_messages").WithArgs(7, 99, true, id, sqlmock.AnyArg(), "reply", false, nil).
				WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(15, time.Now()))
			mock.ExpectExec("UPDATE support_conversations").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/support/conversations/7/messages", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "admin")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var result struct{ Data service.SupportMessage }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, &service.SupportAdminSender{ID: 99, Email: "agent99@example.com"}, result.Data.AdminSender)
		require.Equal(t, "reply", result.Data.Text)
	}
}
