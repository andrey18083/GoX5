package memory

import (
	"context"
	"fmt"
	"sync"

	"example.com/order-service/internal/order"
)

type OrderRepository struct {
	mu     sync.RWMutex
	items  []order.Order
	nextID int64
}

func NewOrderRepository() *OrderRepository {
	return &OrderRepository{
		items:  make([]order.Order, 0),
		nextID: 1,
	}
}

func (r *OrderRepository) Create(_ context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	value.ID = r.nextID
	r.nextID++

	stored := cloneOrder(value)
	r.items = append(r.items, stored)

	return cloneOrder(stored), nil
}

func (r *OrderRepository) GetByID(_ context.Context, id int64) (order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, item := range r.items {
		if item.ID == id {
			return cloneOrder(item), nil
		}
	}

	return order.Order{}, order.ErrOrderNotFound
}

func (r *OrderRepository) List(_ context.Context) ([]order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]order.Order, len(r.items))
	for i, item := range r.items {
		result[i] = cloneOrder(item)
	}

	return result, nil
}

func (r *OrderRepository) Update(_ context.Context, value order.Order, expectedStatus order.Status) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i, item := range r.items {
		if item.ID == value.ID {
			if item.Status != expectedStatus {
				return order.Order{}, fmt.Errorf("%w: status changed concurrently", order.ErrInvalidStatusTransition)
			}
			stored := cloneOrder(value)
			r.items[i] = stored
			return cloneOrder(stored), nil
		}
	}

	return order.Order{}, order.ErrOrderNotFound
}

func cloneOrder(src order.Order) order.Order {
	dst := src

	if src.Items != nil {
		dst.Items = make([]order.Item, len(src.Items))
		copy(dst.Items, src.Items)
	}

	if src.History != nil {
		dst.History = make([]order.StatusChange, len(src.History))
		copy(dst.History, src.History)
	}

	return dst
}
