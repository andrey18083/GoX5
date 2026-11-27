package service

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"example.com/order-service/internal/order"
)

type OrderService struct {
	repository order.Repository
}

func NewOrderService(repository order.Repository) *OrderService {
	return &OrderService{repository: repository}
}

func (s *OrderService) Create(ctx context.Context, input order.CreateOrderInput) (order.Order, error) {
	if len(input.Items) == 0 {
		return order.Order{}, fmt.Errorf("%w: order must contain at least one item", order.ErrInvalidOrder)
	}

	items := make([]order.Item, len(input.Items))
	var totalPrice int64

	for i, item := range input.Items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return order.Order{}, fmt.Errorf("%w: item name cannot be empty", order.ErrInvalidOrder)
		}
		if item.Quantity <= 0 {
			return order.Order{}, fmt.Errorf("%w: item quantity must be positive", order.ErrInvalidOrder)
		}
		if item.Price <= 0 {
			return order.Order{}, fmt.Errorf("%w: item price must be positive", order.ErrInvalidOrder)
		}

		qty := int64(item.Quantity)
		if item.Price > math.MaxInt64/qty {
			return order.Order{}, fmt.Errorf("%w: item total price overflow", order.ErrInvalidOrder)
		}
		lineTotal := item.Price * qty
		if totalPrice > math.MaxInt64-lineTotal {
			return order.Order{}, fmt.Errorf("%w: order total price overflow", order.ErrInvalidOrder)
		}

		items[i] = order.Item{
			Name:     name,
			Quantity: item.Quantity,
			Price:    item.Price,
		}
		totalPrice += lineTotal
	}

	now := time.Now().UTC()
	newOrder := order.Order{
		Items:      items,
		TotalPrice: totalPrice,
		Status:     order.StatusNew,
		CreatedAt:  now,
		History: []order.StatusChange{
			{
				Status:    order.StatusNew,
				ChangedAt: now,
			},
		},
	}

	created, err := s.repository.Create(ctx, newOrder)
	if err != nil {
		return order.Order{}, fmt.Errorf("create order: %w", err)
	}

	return created, nil
}

func (s *OrderService) GetByID(ctx context.Context, id int64) (order.Order, error) {
	if id <= 0 {
		return order.Order{}, fmt.Errorf("%w: order id must be positive", order.ErrInvalidOrder)
	}

	found, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
	}

	return found, nil
}

func (s *OrderService) List(ctx context.Context) ([]order.Order, error) {
	orders, err := s.repository.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}

	return orders, nil
}

func (s *OrderService) UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error) {
	if id <= 0 {
		return order.Order{}, fmt.Errorf("%w: order id must be positive", order.ErrInvalidOrder)
	}
	if !status.IsValid() {
		return order.Order{}, fmt.Errorf("%w: unknown status %q", order.ErrInvalidStatus, status)
	}

	existing, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
	}

	if !isTransitionAllowed(existing.Status, status) {
		return order.Order{}, fmt.Errorf("%w: %s -> %s", order.ErrInvalidStatusTransition, existing.Status, status)
	}

	expectedStatus := existing.Status
	existing.Status = status
	existing.History = append(existing.History, order.StatusChange{
		Status:    status,
		ChangedAt: time.Now().UTC(),
	})

	updated, err := s.repository.Update(ctx, existing, expectedStatus)
	if err != nil {
		return order.Order{}, fmt.Errorf("update order %d: %w", id, err)
	}

	return updated, nil
}

func (s *OrderService) History(ctx context.Context, id int64) ([]order.StatusChange, error) {
	if id <= 0 {
		return nil, fmt.Errorf("%w: order id must be positive", order.ErrInvalidOrder)
	}

	existing, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get order %d history: %w", id, err)
	}

	history := make([]order.StatusChange, len(existing.History))
	copy(history, existing.History)

	sort.SliceStable(history, func(i, j int) bool {
		return history[i].ChangedAt.Before(history[j].ChangedAt)
	})

	return history, nil
}

func isTransitionAllowed(from, to order.Status) bool {
	switch from {
	case order.StatusNew:
		return to == order.StatusProcessing || to == order.StatusCancelled
	case order.StatusProcessing:
		return to == order.StatusCompleted || to == order.StatusCancelled
	default:
		return false
	}
}
