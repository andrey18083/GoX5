package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/repository/postgres"
	"example.com/order-service/migrations"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	explicit := dsn != ""
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
		if dsn != "" {
			explicit = true
		} else {
			dsn = "postgres://postgres:postgres@localhost:5432/orders?sslmode=disable"
		}
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		if !explicit {
			t.Skipf("skipping postgres integration tests: %v", err)
		}
		require.NoError(t, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		if !explicit {
			t.Skipf("postgres is not reachable: %v", err)
		}
		require.NoError(t, err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	require.NoError(t, migrations.Down(ctx, db))
	require.NoError(t, migrations.Up(ctx, db))
	require.NoError(t, migrations.Up(ctx, db))

	return db
}

func truncateOrders(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`TRUNCATE TABLE orders RESTART IDENTITY CASCADE`)
	require.NoError(t, err)
}

func TestPostgresOrderRepository_CRUDAndTransactions(t *testing.T) {
	db := openTestDB(t)
	truncateOrders(t, db)

	repo := postgres.NewOrderRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)

	created, err := repo.Create(ctx, order.Order{
		Items: []order.Item{
			{Name: "Keyboard", Quantity: 1, Price: 500000},
			{Name: "Mouse", Quantity: 2, Price: 150000},
		},
		TotalPrice: 800000,
		Status:     order.StatusNew,
		CreatedAt:  now,
		History: []order.StatusChange{
			{Status: order.StatusNew, ChangedAt: now},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), created.ID)

	found, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created.ID, found.ID)
	assert.Equal(t, int64(800000), found.TotalPrice)
	assert.Equal(t, order.StatusNew, found.Status)
	require.Len(t, found.Items, 2)
	require.Len(t, found.History, 1)

	_, err = repo.GetByID(ctx, 9999)
	assert.ErrorIs(t, err, order.ErrOrderNotFound)

	list, err := repo.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, created.ID, list[0].ID)

	_, err = repo.Create(ctx, order.Order{
		Items: []order.Item{
			{Name: "", Quantity: 1, Price: 100},
		},
		TotalPrice: 100,
		Status:     order.StatusNew,
		CreatedAt:  now,
		History: []order.StatusChange{
			{Status: order.StatusNew, ChangedAt: now},
		},
	})
	require.Error(t, err)

	listAfterFail, err := repo.List(ctx)
	require.NoError(t, err)
	assert.Len(t, listAfterFail, 1)

	found.Status = order.StatusProcessing
	found.History = append(found.History, order.StatusChange{
		Status:    order.StatusProcessing,
		ChangedAt: now.Add(time.Minute),
	})

	updated, err := repo.Update(ctx, found, order.StatusNew)
	require.NoError(t, err)
	assert.Equal(t, order.StatusProcessing, updated.Status)

	reloaded, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, order.StatusProcessing, reloaded.Status)
	require.Len(t, reloaded.History, 2)
	assert.Equal(t, order.StatusNew, reloaded.History[0].Status)
	assert.Equal(t, order.StatusProcessing, reloaded.History[1].Status)
}

func TestPostgresOrderRepository_ConcurrentStatusUpdate(t *testing.T) {
	db := openTestDB(t)
	truncateOrders(t, db)

	repo := postgres.NewOrderRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)

	created, err := repo.Create(ctx, order.Order{
		Items:      []order.Item{{Name: "Keyboard", Quantity: 1, Price: 500000}},
		TotalPrice: 500000,
		Status:     order.StatusNew,
		CreatedAt:  now,
		History:    []order.StatusChange{{Status: order.StatusNew, ChangedAt: now}},
	})
	require.NoError(t, err)

	const workers = 2
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			nextStatus := order.StatusProcessing
			if idx == 1 {
				nextStatus = order.StatusCancelled
			}

			candidate := created
			candidate.Status = nextStatus
			candidate.History = append([]order.StatusChange{}, created.History...)
			candidate.History = append(candidate.History, order.StatusChange{
				Status:    nextStatus,
				ChangedAt: now.Add(time.Second),
			})

			_, err := repo.Update(ctx, candidate, order.StatusNew)
			errs <- err
		}(i)
	}

	wg.Wait()
	close(errs)

	var successes, conflicts int
	for err := range errs {
		if err == nil {
			successes++
		} else if errors.Is(err, order.ErrInvalidStatusTransition) {
			conflicts++
		} else {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	assert.Equal(t, 1, successes)
	assert.Equal(t, 1, conflicts)

	finalOrder, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Len(t, finalOrder.History, 2)
}
