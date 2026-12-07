package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"example.com/order-service/internal/order"
)

type OrderRepository struct {
	db *sql.DB
}

func NewOrderRepository(db *sql.DB) *OrderRepository {
	return &OrderRepository{db: db}
}

func (r *OrderRepository) Create(ctx context.Context, value order.Order) (order.Order, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return order.Order{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	err = tx.QueryRowContext(
		ctx,
		`INSERT INTO orders (total_price, status, created_at) VALUES ($1, $2, $3) RETURNING id`,
		value.TotalPrice,
		string(value.Status),
		value.CreatedAt,
	).Scan(&value.ID)
	if err != nil {
		return order.Order{}, fmt.Errorf("insert order: %w", err)
	}

	for _, item := range value.Items {
		_, err = tx.ExecContext(
			ctx,
			`INSERT INTO order_items (order_id, name, quantity, price) VALUES ($1, $2, $3, $4)`,
			value.ID,
			item.Name,
			item.Quantity,
			item.Price,
		)
		if err != nil {
			return order.Order{}, fmt.Errorf("insert order item: %w", err)
		}
	}

	for _, h := range value.History {
		_, err = tx.ExecContext(
			ctx,
			`INSERT INTO order_status_history (order_id, status, changed_at) VALUES ($1, $2, $3)`,
			value.ID,
			string(h.Status),
			h.ChangedAt,
		)
		if err != nil {
			return order.Order{}, fmt.Errorf("insert status history: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return order.Order{}, fmt.Errorf("commit tx: %w", err)
	}

	return cloneOrder(value), nil
}

func (r *OrderRepository) GetByID(ctx context.Context, id int64) (order.Order, error) {
	var ord order.Order
	var status string

	err := r.db.QueryRowContext(
		ctx,
		`SELECT id, total_price, status, created_at FROM orders WHERE id = $1`,
		id,
	).Scan(&ord.ID, &ord.TotalPrice, &status, &ord.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return order.Order{}, order.ErrOrderNotFound
	}
	if err != nil {
		return order.Order{}, fmt.Errorf("select order: %w", err)
	}
	ord.Status = order.Status(status)

	items, err := r.loadItems(ctx, id)
	if err != nil {
		return order.Order{}, err
	}
	ord.Items = items

	history, err := r.loadHistory(ctx, id)
	if err != nil {
		return order.Order{}, err
	}
	ord.History = history

	return ord, nil
}

func (r *OrderRepository) List(ctx context.Context) ([]order.Order, error) {
	rows, err := r.db.QueryContext(
		ctx,
		`SELECT id, total_price, status, created_at FROM orders ORDER BY created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("select orders: %w", err)
	}
	defer rows.Close()

	orders := make([]order.Order, 0)
	indexByID := make(map[int64]int)

	for rows.Next() {
		var ord order.Order
		var status string
		if err := rows.Scan(&ord.ID, &ord.TotalPrice, &status, &ord.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan order: %w", err)
		}
		ord.Status = order.Status(status)
		ord.Items = make([]order.Item, 0)
		ord.History = make([]order.StatusChange, 0)

		indexByID[ord.ID] = len(orders)
		orders = append(orders, ord)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate orders: %w", err)
	}

	if len(orders) == 0 {
		return orders, nil
	}

	itemRows, err := r.db.QueryContext(
		ctx,
		`SELECT order_id, name, quantity, price FROM order_items ORDER BY order_id ASC, id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("select order items: %w", err)
	}
	defer itemRows.Close()

	for itemRows.Next() {
		var orderID int64
		var item order.Item
		if err := itemRows.Scan(&orderID, &item.Name, &item.Quantity, &item.Price); err != nil {
			return nil, fmt.Errorf("scan order item: %w", err)
		}
		if idx, ok := indexByID[orderID]; ok {
			orders[idx].Items = append(orders[idx].Items, item)
		}
	}
	if err := itemRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate order items: %w", err)
	}

	histRows, err := r.db.QueryContext(
		ctx,
		`SELECT order_id, status, changed_at FROM order_status_history ORDER BY order_id ASC, changed_at ASC, id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("select order history: %w", err)
	}
	defer histRows.Close()

	for histRows.Next() {
		var orderID int64
		var status string
		var changedAt order.StatusChange
		if err := histRows.Scan(&orderID, &status, &changedAt.ChangedAt); err != nil {
			return nil, fmt.Errorf("scan order history: %w", err)
		}
		changedAt.Status = order.Status(status)
		if idx, ok := indexByID[orderID]; ok {
			orders[idx].History = append(orders[idx].History, changedAt)
		}
	}
	if err := histRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate order history: %w", err)
	}

	return orders, nil
}

func (r *OrderRepository) Update(ctx context.Context, value order.Order, expectedStatus order.Status) (order.Order, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return order.Order{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var currentStatus string
	err = tx.QueryRowContext(
		ctx,
		`SELECT status FROM orders WHERE id = $1 FOR UPDATE`,
		value.ID,
	).Scan(&currentStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return order.Order{}, order.ErrOrderNotFound
	}
	if err != nil {
		return order.Order{}, fmt.Errorf("lock order: %w", err)
	}

	if order.Status(currentStatus) != expectedStatus {
		return order.Order{}, fmt.Errorf("%w: status changed concurrently", order.ErrInvalidStatusTransition)
	}

	_, err = tx.ExecContext(
		ctx,
		`UPDATE orders SET status = $1 WHERE id = $2`,
		string(value.Status),
		value.ID,
	)
	if err != nil {
		return order.Order{}, fmt.Errorf("update order status: %w", err)
	}

	if len(value.History) > 0 {
		lastChange := value.History[len(value.History)-1]
		_, err = tx.ExecContext(
			ctx,
			`INSERT INTO order_status_history (order_id, status, changed_at) VALUES ($1, $2, $3)`,
			value.ID,
			string(lastChange.Status),
			lastChange.ChangedAt,
		)
		if err != nil {
			return order.Order{}, fmt.Errorf("insert status change: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return order.Order{}, fmt.Errorf("commit tx: %w", err)
	}

	return cloneOrder(value), nil
}

func (r *OrderRepository) loadItems(ctx context.Context, orderID int64) ([]order.Item, error) {
	rows, err := r.db.QueryContext(
		ctx,
		`SELECT name, quantity, price FROM order_items WHERE order_id = $1 ORDER BY id ASC`,
		orderID,
	)
	if err != nil {
		return nil, fmt.Errorf("select order items: %w", err)
	}
	defer rows.Close()

	items := make([]order.Item, 0)
	for rows.Next() {
		var item order.Item
		if err := rows.Scan(&item.Name, &item.Quantity, &item.Price); err != nil {
			return nil, fmt.Errorf("scan order item: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate order items: %w", err)
	}

	return items, nil
}

func (r *OrderRepository) loadHistory(ctx context.Context, orderID int64) ([]order.StatusChange, error) {
	rows, err := r.db.QueryContext(
		ctx,
		`SELECT status, changed_at FROM order_status_history WHERE order_id = $1 ORDER BY changed_at ASC, id ASC`,
		orderID,
	)
	if err != nil {
		return nil, fmt.Errorf("select order history: %w", err)
	}
	defer rows.Close()

	history := make([]order.StatusChange, 0)
	for rows.Next() {
		var item order.StatusChange
		var status string
		if err := rows.Scan(&status, &item.ChangedAt); err != nil {
			return nil, fmt.Errorf("scan order history: %w", err)
		}
		item.Status = order.Status(status)
		history = append(history, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate order history: %w", err)
	}

	return history, nil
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
