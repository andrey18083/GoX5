# Order Service

HTTP - сервис управления заказами

## Структура проекта 

- `cmd/api/main.go` - сборка и запуск сервера 
- `migrations` - SQL-миграции (`up`/`down`) для таблиц `orders`, `order_items`, `order_status_history`
- `internal/order` - модели, интерфейс и ошбки 
- `internal/service` - валидация заказов, расчёт итоговой стоимости, проверка переходов между статусами и история
- `internal/repository/postgres` - SQL-репозиторий на `database/sql` + `pgx/v5`
- `internal/handler` - маршруты, обработчики, восстановление после паники 
- `docs` - сгенерированная специфика

## Эндпоинты

- `GET /health` - проверка состояния сервиса (`200`)
- `POST /api/v1/orders` - создание заказа (`201`, `400`, `500`)
- `GET /api/v1/orders` - список всех заказов (`200`, `500`)
- `GET /api/v1/orders/{id}` - получение заказа (`200`, `400`, `404`, `500`)
- `PATCH /api/v1/orders/{id}/status` - смена статуса (`200`, `400`, `404`, `409`, `500`)
- `GET /api/v1/orders/{id}/history` - история смены статусов (`200`, `400`, `404`, `500`)
- `GET /swagger/index.html` - документация Swagger 

Допустимые переходы статусов:

- `new` -> `processing`, `cancelled`
- `processing` -> `completed`, `cancelled`
- `completed` и `cancelled` - конечные статусы

Формат ошибок:

```json
{
  "error": "status transition is not allowed",
  "code": "INVALID_STATUS_TRANSITION"
}
```

## Запуск через Docker Compose 

Версия GO: 1.25 и выше 

```bash
cp .env.example .env
docker compose up --build -d
```

Сервис будет доступен на http://localhost:8080, Swagger UI — на http://localhost:8080/swagger/index.html.

Остановка контейнеров:
```bash
docker compose down
```

## Локальный запуск с PostgreSQL в Docker

Если нужно запускать приложение и тесты локально с хоста то выполняем следующее:

```bash
cd go-orders-current-control-starter
docker compose up -d postgres
go run ./cmd/api
```

По умолчанию: `:8080`(переопределяется через `HTTP_ADDR`)

Swagger после запуска: `http://localhost:8080/swagger/index.html`

Пример создания заказа:
```bash
curl -X POST http://localhost:8080/api/v1/orders \
  -H "Content-Type: application/json" \
  -d '{"items":[{"name":"Keyboard","quantity":1,"price":500000}]}'
```

## Проверки

Для прогона всех тестов база должна быть запущена и выполнено следующее:

```bash
docker compose up -d postgres
go test -race ./...
go test ./internal/... -cover
go vet ./...
go build ./...
```

Если менять аннотацию, то документацию Swagger перегенерировать командой:

```bash
swag init -g cmd/api/main.go -o docs
```

После правок:

```cmd
gofmt -w .
go test -race ./...
go test ./internal/service/... -cover
go vet ./...
go build ./...
```