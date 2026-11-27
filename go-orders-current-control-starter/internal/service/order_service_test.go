package service_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubOrderRepository struct {
	createFn  func(ctx context.Context, value order.Order) (order.Order, error)
	getByIDFn func(ctx context.Context, id int64) (order.Order, error)
	listFn    func(ctx context.Context) ([]order.Order, error)
	updateFn  func(ctx context.Context, value order.Order, expectedStatus order.Status) (order.Order, error)
}

func (r *stubOrderRepository) Create(ctx context.Context, value order.Order) (order.Order, error) {
	if r.createFn != nil {
		return r.createFn(ctx, value)
	}
	value.ID = 1
	return value, nil
}

func (r *stubOrderRepository) GetByID(ctx context.Context, id int64) (order.Order, error) {
	if r.getByIDFn != nil {
		return r.getByIDFn(ctx, id)
	}
	return order.Order{}, order.ErrOrderNotFound
}

func (r *stubOrderRepository) List(ctx context.Context) ([]order.Order, error) {
	if r.listFn != nil {
		return r.listFn(ctx)
	}
	return []order.Order{}, nil
}

func (r *stubOrderRepository) Update(ctx context.Context, value order.Order, expectedStatus order.Status) (order.Order, error) {
	if r.updateFn != nil {
		return r.updateFn(ctx, value, expectedStatus)
	}
	return value, nil
}

func TestOrderService_Create(t *testing.T) {
	repoErr := errors.New("storage failure")

	tests := []struct {
		name      string
		input     order.CreateOrderInput
		repo      *stubOrderRepository
		wantTotal int64
		wantErr   error
	}{
		{
			name: "valid order with multiple items",
			input: order.CreateOrderInput{
				Items: []order.Item{
					{Name: "Keyboard", Quantity: 1, Price: 500000},
					{Name: "Mouse", Quantity: 2, Price: 150000},
				},
			},
			repo:      &stubOrderRepository{},
			wantTotal: 800000,
		},
		{
			name:    "empty items slice",
			input:   order.CreateOrderInput{Items: []order.Item{}},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "empty item name",
			input: order.CreateOrderInput{
				Items: []order.Item{{Name: "", Quantity: 1, Price: 100}},
			},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "whitespace item name",
			input: order.CreateOrderInput{
				Items: []order.Item{{Name: "   ", Quantity: 1, Price: 100}},
			},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "zero quantity",
			input: order.CreateOrderInput{
				Items: []order.Item{{Name: "Keyboard", Quantity: 0, Price: 100}},
			},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "negative quantity",
			input: order.CreateOrderInput{
				Items: []order.Item{{Name: "Keyboard", Quantity: -2, Price: 100}},
			},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "zero price",
			input: order.CreateOrderInput{
				Items: []order.Item{{Name: "Keyboard", Quantity: 1, Price: 0}},
			},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "negative price",
			input: order.CreateOrderInput{
				Items: []order.Item{{Name: "Keyboard", Quantity: 1, Price: -50}},
			},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "item multiplication overflow",
			input: order.CreateOrderInput{
				Items: []order.Item{{Name: "Keyboard", Quantity: 2, Price: math.MaxInt64}},
			},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "order sum overflow",
			input: order.CreateOrderInput{
				Items: []order.Item{
					{Name: "Item 1", Quantity: 1, Price: math.MaxInt64},
					{Name: "Item 2", Quantity: 1, Price: 1},
				},
			},
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "repository error",
			input: order.CreateOrderInput{
				Items: []order.Item{{Name: "Keyboard", Quantity: 1, Price: 500000}},
			},
			repo: &stubOrderRepository{
				createFn: func(context.Context, order.Order) (order.Order, error) {
					return order.Order{}, repoErr
				},
			},
			wantErr: repoErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := service.NewOrderService(tc.repo)
			got, err := svc.Create(context.Background(), tc.input)

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, int64(1), got.ID)
			assert.Equal(t, tc.wantTotal, got.TotalPrice)
			assert.Equal(t, order.StatusNew, got.Status)
			assert.False(t, got.CreatedAt.IsZero())
			require.Len(t, got.History, 1)
			assert.Equal(t, order.StatusNew, got.History[0].Status)
		})
	}
}

func TestOrderService_GetByID(t *testing.T) {
	existing := order.Order{
		ID:         7,
		TotalPrice: 500000,
		Status:     order.StatusNew,
	}

	tests := []struct {
		name    string
		id      int64
		repo    *stubOrderRepository
		want    order.Order
		wantErr error
	}{
		{
			name: "existing order",
			id:   7,
			repo: &stubOrderRepository{
				getByIDFn: func(_ context.Context, id int64) (order.Order, error) {
					if id == 7 {
						return existing, nil
					}
					return order.Order{}, order.ErrOrderNotFound
				},
			},
			want: existing,
		},
		{
			name:    "missing order",
			id:      99,
			repo:    &stubOrderRepository{},
			wantErr: order.ErrOrderNotFound,
		},
		{
			name:    "non-positive id",
			id:      0,
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := service.NewOrderService(tc.repo)
			got, err := svc.GetByID(context.Background(), tc.id)

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestOrderService_List(t *testing.T) {
	repoErr := errors.New("read error")

	tests := []struct {
		name    string
		repo    *stubOrderRepository
		want    []order.Order
		wantErr error
	}{
		{
			name: "non-empty list",
			repo: &stubOrderRepository{
				listFn: func(context.Context) ([]order.Order, error) {
					return []order.Order{
						{ID: 1, Status: order.StatusNew, TotalPrice: 100},
						{ID: 2, Status: order.StatusProcessing, TotalPrice: 200},
					}, nil
				},
			},
			want: []order.Order{
				{ID: 1, Status: order.StatusNew, TotalPrice: 100},
				{ID: 2, Status: order.StatusProcessing, TotalPrice: 200},
			},
		},
		{
			name: "empty list",
			repo: &stubOrderRepository{},
			want: []order.Order{},
		},
		{
			name: "repository error",
			repo: &stubOrderRepository{
				listFn: func(context.Context) ([]order.Order, error) {
					return nil, repoErr
				},
			},
			wantErr: repoErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := service.NewOrderService(tc.repo)
			got, err := svc.List(context.Background())

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestOrderService_UpdateStatus(t *testing.T) {
	baseTime := time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)
	updateErr := errors.New("update failed")

	tests := []struct {
		name       string
		id         int64
		fromStatus order.Status
		toStatus   order.Status
		updateErr  error
		missing    bool
		wantErr    error
	}{
		{
			name:       "new to processing",
			id:         1,
			fromStatus: order.StatusNew,
			toStatus:   order.StatusProcessing,
		},
		{
			name:       "new to cancelled",
			id:         1,
			fromStatus: order.StatusNew,
			toStatus:   order.StatusCancelled,
		},
		{
			name:       "processing to completed",
			id:         1,
			fromStatus: order.StatusProcessing,
			toStatus:   order.StatusCompleted,
		},
		{
			name:       "processing to cancelled",
			id:         1,
			fromStatus: order.StatusProcessing,
			toStatus:   order.StatusCancelled,
		},
		{
			name:       "disallowed new to completed",
			id:         1,
			fromStatus: order.StatusNew,
			toStatus:   order.StatusCompleted,
			wantErr:    order.ErrInvalidStatusTransition,
		},
		{
			name:       "disallowed new to new",
			id:         1,
			fromStatus: order.StatusNew,
			toStatus:   order.StatusNew,
			wantErr:    order.ErrInvalidStatusTransition,
		},
		{
			name:       "disallowed processing to new",
			id:         1,
			fromStatus: order.StatusProcessing,
			toStatus:   order.StatusNew,
			wantErr:    order.ErrInvalidStatusTransition,
		},
		{
			name:       "final completed cannot change",
			id:         1,
			fromStatus: order.StatusCompleted,
			toStatus:   order.StatusCancelled,
			wantErr:    order.ErrInvalidStatusTransition,
		},
		{
			name:       "final cancelled cannot change",
			id:         1,
			fromStatus: order.StatusCancelled,
			toStatus:   order.StatusProcessing,
			wantErr:    order.ErrInvalidStatusTransition,
		},
		{
			name:       "unknown target status",
			id:         1,
			fromStatus: order.StatusNew,
			toStatus:   order.Status("shipped"),
			wantErr:    order.ErrInvalidStatus,
		},
		{
			name:    "invalid id",
			id:      -1,
			wantErr: order.ErrInvalidOrder,
		},
		{
			name:     "order not found",
			id:       404,
			toStatus: order.StatusProcessing,
			missing:  true,
			wantErr:  order.ErrOrderNotFound,
		},
		{
			name:       "concurrent status conflict",
			id:         1,
			fromStatus: order.StatusNew,
			toStatus:   order.StatusProcessing,
			updateErr:  order.ErrInvalidStatusTransition,
			wantErr:    order.ErrInvalidStatusTransition,
		},
		{
			name:       "repository update error",
			id:         1,
			fromStatus: order.StatusNew,
			toStatus:   order.StatusProcessing,
			updateErr:  updateErr,
			wantErr:    updateErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &stubOrderRepository{
				getByIDFn: func(_ context.Context, id int64) (order.Order, error) {
					if tc.missing {
						return order.Order{}, order.ErrOrderNotFound
					}
					return order.Order{
						ID:     id,
						Status: tc.fromStatus,
						History: []order.StatusChange{
							{Status: tc.fromStatus, ChangedAt: baseTime},
						},
					}, nil
				},
				updateFn: func(_ context.Context, value order.Order, _ order.Status) (order.Order, error) {
					if tc.updateErr != nil {
						return order.Order{}, tc.updateErr
					}
					return value, nil
				},
			}

			svc := service.NewOrderService(repo)
			got, err := svc.UpdateStatus(context.Background(), tc.id, tc.toStatus)

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.toStatus, got.Status)
			require.Len(t, got.History, 2)
			assert.Equal(t, tc.fromStatus, got.History[0].Status)
			assert.Equal(t, tc.toStatus, got.History[1].Status)
			assert.False(t, got.History[1].ChangedAt.Before(got.History[0].ChangedAt))
		})
	}
}

func TestOrderService_History(t *testing.T) {
	t1 := time.Date(2025, 1, 10, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t1.Add(15 * time.Minute)

	tests := []struct {
		name    string
		id      int64
		repo    *stubOrderRepository
		want    []order.StatusChange
		wantErr error
	}{
		{
			name: "chronological order preserved",
			id:   1,
			repo: &stubOrderRepository{
				getByIDFn: func(_ context.Context, id int64) (order.Order, error) {
					return order.Order{
						ID: id,
						History: []order.StatusChange{
							{Status: order.StatusCompleted, ChangedAt: t3},
							{Status: order.StatusNew, ChangedAt: t1},
							{Status: order.StatusProcessing, ChangedAt: t2},
						},
					}, nil
				},
			},
			want: []order.StatusChange{
				{Status: order.StatusNew, ChangedAt: t1},
				{Status: order.StatusProcessing, ChangedAt: t2},
				{Status: order.StatusCompleted, ChangedAt: t3},
			},
		},
		{
			name:    "missing order",
			id:      999,
			repo:    &stubOrderRepository{},
			wantErr: order.ErrOrderNotFound,
		},
		{
			name:    "invalid id",
			id:      0,
			repo:    &stubOrderRepository{},
			wantErr: order.ErrInvalidOrder,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := service.NewOrderService(tc.repo)
			got, err := svc.History(context.Background(), tc.id)

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			for i := 1; i < len(got); i++ {
				assert.False(t, got[i].ChangedAt.Before(got[i-1].ChangedAt))
			}
		})
	}
}
