package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubOrderService struct {
	createFn       func(ctx context.Context, input order.CreateOrderInput) (order.Order, error)
	getByIDFn      func(ctx context.Context, id int64) (order.Order, error)
	listFn         func(ctx context.Context) ([]order.Order, error)
	updateStatusFn func(ctx context.Context, id int64, status order.Status) (order.Order, error)
	historyFn      func(ctx context.Context, id int64) ([]order.StatusChange, error)
}

func (s *stubOrderService) Create(ctx context.Context, input order.CreateOrderInput) (order.Order, error) {
	if s.createFn != nil {
		return s.createFn(ctx, input)
	}
	return order.Order{}, nil
}

func (s *stubOrderService) GetByID(ctx context.Context, id int64) (order.Order, error) {
	if s.getByIDFn != nil {
		return s.getByIDFn(ctx, id)
	}
	return order.Order{}, nil
}

func (s *stubOrderService) List(ctx context.Context) ([]order.Order, error) {
	if s.listFn != nil {
		return s.listFn(ctx)
	}
	return []order.Order{}, nil
}

func (s *stubOrderService) UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error) {
	if s.updateStatusFn != nil {
		return s.updateStatusFn(ctx, id, status)
	}
	return order.Order{}, nil
}

func (s *stubOrderService) History(ctx context.Context, id int64) ([]order.StatusChange, error) {
	if s.historyFn != nil {
		return s.historyFn(ctx, id)
	}
	return []order.StatusChange{}, nil
}

type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func newTestLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, nil))
}

func TestRouter_Health(t *testing.T) {
	var logBuf bytes.Buffer
	router := handler.NewRouter(&stubOrderService{}, newTestLogger(&logBuf))

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotEmpty(t, rec.Header().Get("X-Request-ID"))

	var resp map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "ok", resp["status"])

	var logEntry map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(logBuf.Bytes()), &logEntry))
	assert.Equal(t, http.MethodGet, logEntry["method"])
	assert.Equal(t, "/health", logEntry["path"])
	assert.Equal(t, float64(http.StatusOK), logEntry["status"])
	assert.NotEmpty(t, logEntry["request_id"])
	assert.Contains(t, logEntry, "duration")
}

func TestRouter_CreateOrder(t *testing.T) {
	now := time.Date(2025, 2, 1, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		body       string
		svc        *stubOrderService
		wantStatus int
		wantCode   string
	}{
		{
			name: "created",
			body: `{"items":[{"name":"Keyboard","quantity":1,"price":500000}]}`,
			svc: &stubOrderService{
				createFn: func(_ context.Context, input order.CreateOrderInput) (order.Order, error) {
					return order.Order{
						ID:         1,
						Items:      input.Items,
						TotalPrice: 500000,
						Status:     order.StatusNew,
						CreatedAt:  now,
					}, nil
				},
			},
			wantStatus: http.StatusCreated,
		},
		{
			name:       "invalid json syntax",
			body:       `{"items":`,
			svc:        &stubOrderService{},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_JSON",
		},
		{
			name:       "trailing second json object",
			body:       `{"items":[{"name":"Keyboard","quantity":1,"price":500000}]}{"extra":true}`,
			svc:        &stubOrderService{},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_JSON",
		},
		{
			name: "validation error from service",
			body: `{"items":[]}`,
			svc: &stubOrderService{
				createFn: func(context.Context, order.CreateOrderInput) (order.Order, error) {
					return order.Order{}, order.ErrInvalidOrder
				},
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_ORDER",
		},
		{
			name: "internal error hides details",
			body: `{"items":[{"name":"Keyboard","quantity":1,"price":500000}]}`,
			svc: &stubOrderService{
				createFn: func(context.Context, order.CreateOrderInput) (order.Order, error) {
					return order.Order{}, errors.New("secret db error")
				},
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   "INTERNAL_ERROR",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			router := handler.NewRouter(tc.svc, newTestLogger(&logBuf))

			req := httptest.NewRequest(http.MethodPost, "/api/v1/orders", bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantCode != "" {
				var errResp errorBody
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
				assert.Equal(t, tc.wantCode, errResp.Code)
				assert.NotContains(t, errResp.Error, "secret db error")
				return
			}

			var created order.Order
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
			assert.Equal(t, int64(1), created.ID)
			assert.Equal(t, int64(500000), created.TotalPrice)
		})
	}
}

func TestRouter_GetAndListOrders(t *testing.T) {
	now := time.Date(2025, 2, 1, 10, 0, 0, 0, time.UTC)

	t.Run("list orders", func(t *testing.T) {
		var logBuf bytes.Buffer
		svc := &stubOrderService{
			listFn: func(context.Context) ([]order.Order, error) {
				return []order.Order{
					{ID: 1, Status: order.StatusNew, TotalPrice: 100, CreatedAt: now},
				}, nil
			},
		}
		router := handler.NewRouter(svc, newTestLogger(&logBuf))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/orders", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		var got []order.Order
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Len(t, got, 1)
		assert.Equal(t, int64(1), got[0].ID)
	})

	t.Run("get order by id", func(t *testing.T) {
		var logBuf bytes.Buffer
		svc := &stubOrderService{
			getByIDFn: func(_ context.Context, id int64) (order.Order, error) {
				if id == 1 {
					return order.Order{ID: 1, Status: order.StatusNew, TotalPrice: 100, CreatedAt: now}, nil
				}
				return order.Order{}, order.ErrOrderNotFound
			},
		}
		router := handler.NewRouter(svc, newTestLogger(&logBuf))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/orders/1", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)

		reqNotFound := httptest.NewRequest(http.MethodGet, "/api/v1/orders/99", nil)
		recNotFound := httptest.NewRecorder()
		router.ServeHTTP(recNotFound, reqNotFound)
		assert.Equal(t, http.StatusNotFound, recNotFound.Code)

		reqBadID := httptest.NewRequest(http.MethodGet, "/api/v1/orders/abc", nil)
		recBadID := httptest.NewRecorder()
		router.ServeHTTP(recBadID, reqBadID)
		assert.Equal(t, http.StatusBadRequest, recBadID.Code)
	})
}

func TestRouter_UpdateStatusAndHistory(t *testing.T) {
	now := time.Date(2025, 2, 1, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		path       string
		body       string
		svc        *stubOrderService
		wantStatus int
		wantCode   string
	}{
		{
			name: "valid status update",
			path: "/api/v1/orders/1/status",
			body: `{"status":"processing"}`,
			svc: &stubOrderService{
				updateStatusFn: func(_ context.Context, id int64, status order.Status) (order.Order, error) {
					return order.Order{ID: id, Status: status, TotalPrice: 100, CreatedAt: now}, nil
				},
			},
			wantStatus: http.StatusOK,
		},
		{
			name:       "invalid status id",
			path:       "/api/v1/orders/0/status",
			body:       `{"status":"processing"}`,
			svc:        &stubOrderService{},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_ORDER_ID",
		},
		{
			name:       "trailing json on patch",
			path:       "/api/v1/orders/1/status",
			body:       `{"status":"processing"}{"status":"completed"}`,
			svc:        &stubOrderService{},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_JSON",
		},
		{
			name: "invalid transition returns 409",
			path: "/api/v1/orders/1/status",
			body: `{"status":"completed"}`,
			svc: &stubOrderService{
				updateStatusFn: func(context.Context, int64, order.Status) (order.Order, error) {
					return order.Order{}, order.ErrInvalidStatusTransition
				},
			},
			wantStatus: http.StatusConflict,
			wantCode:   "INVALID_STATUS_TRANSITION",
		},
		{
			name: "unknown status returns 400",
			path: "/api/v1/orders/1/status",
			body: `{"status":"unknown"}`,
			svc: &stubOrderService{
				updateStatusFn: func(context.Context, int64, order.Status) (order.Order, error) {
					return order.Order{}, order.ErrInvalidStatus
				},
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_STATUS",
		},
		{
			name: "order not found returns 404",
			path: "/api/v1/orders/10/status",
			body: `{"status":"processing"}`,
			svc: &stubOrderService{
				updateStatusFn: func(context.Context, int64, order.Status) (order.Order, error) {
					return order.Order{}, order.ErrOrderNotFound
				},
			},
			wantStatus: http.StatusNotFound,
			wantCode:   "ORDER_NOT_FOUND",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			router := handler.NewRouter(tc.svc, newTestLogger(&logBuf))

			req := httptest.NewRequest(http.MethodPatch, tc.path, bytes.NewBufferString(tc.body))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantCode != "" {
				var errResp errorBody
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
				assert.Equal(t, tc.wantCode, errResp.Code)
			}
		})
	}

	t.Run("history success and errors", func(t *testing.T) {
		var logBuf bytes.Buffer
		svc := &stubOrderService{
			historyFn: func(_ context.Context, id int64) ([]order.StatusChange, error) {
				if id == 1 {
					return []order.StatusChange{
						{Status: order.StatusNew, ChangedAt: now},
						{Status: order.StatusProcessing, ChangedAt: now.Add(time.Minute)},
					}, nil
				}
				return nil, order.ErrOrderNotFound
			},
		}
		router := handler.NewRouter(svc, newTestLogger(&logBuf))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/orders/1/history", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)

		var hist []order.StatusChange
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &hist))
		require.Len(t, hist, 2)

		reqNotFound := httptest.NewRequest(http.MethodGet, "/api/v1/orders/55/history", nil)
		recNotFound := httptest.NewRecorder()
		router.ServeHTTP(recNotFound, reqNotFound)
		assert.Equal(t, http.StatusNotFound, recNotFound.Code)

		reqBadID := httptest.NewRequest(http.MethodGet, "/api/v1/orders/-3/history", nil)
		recBadID := httptest.NewRecorder()
		router.ServeHTTP(recBadID, reqBadID)
		assert.Equal(t, http.StatusBadRequest, recBadID.Code)
	})
}

func TestRouter_PanicRecoveryAndLogging(t *testing.T) {
	var logBuf bytes.Buffer
	svc := &stubOrderService{
		listFn: func(context.Context) ([]order.Order, error) {
			panic("unexpected boom")
		},
	}
	router := handler.NewRouter(svc, newTestLogger(&logBuf))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/orders", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusInternalServerError, rec.Code)

	var errResp errorBody
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
	assert.Equal(t, "INTERNAL_ERROR", errResp.Code)

	lines := bytes.Split(bytes.TrimSpace(logBuf.Bytes()), []byte("\n"))
	require.GreaterOrEqual(t, len(lines), 2)

	var sawPanic, sawRequest bool
	for _, line := range lines {
		var entry map[string]any
		require.NoError(t, json.Unmarshal(line, &entry))
		if entry["msg"] == "panic recovered" {
			sawPanic = true
		}
		if entry["msg"] == "http request" {
			sawRequest = true
			assert.Equal(t, http.MethodGet, entry["method"])
			assert.Equal(t, "/api/v1/orders", entry["path"])
			assert.Equal(t, float64(http.StatusInternalServerError), entry["status"])
			assert.NotEmpty(t, entry["request_id"])
			assert.Contains(t, entry, "duration")
		}
	}

	assert.True(t, sawPanic)
	assert.True(t, sawRequest)
}
