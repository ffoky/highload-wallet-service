# Highload Wallet Service

Сервис управления балансом кошельков с поддержкой высокой конкурентной нагрузки.

**Стек:** Go 1.26, PostgreSQL 18, Docker, docker-compose

## Запуск

1.Создать config.env из .env.example(скрыл его, так как env нельзя пушить в репо)
```shell
make config
```

2. Поднять сервис
```shell
make up
```

## API
POST /api/v1/wallet
{
"walletId": "UUID",
"operationType": "DEPOSIT" | "WITHDRAW",
"amount": 1000
}
GET /api/v1/wallets/{walletId}

Добавил `Idempotency-Key: UUID`,чтобы повторный запрос с тем же ключом
возвращал закешированный ответ без повторного изменения баланса, что полезно при сбоях.

## Тесты

```shell
make test       
make loadtest   # нагрузочные тесты
```

## Что сделал в этой ветке

Первое что пришло в голову было читать баланс, прибавлять в коде, и писать обратно.
Но это работает некорректно, потому пока читаем и считаем, другой запрос успевает изменить ту же строку
и одно из обновлений может  потеряеться.
Транзакции тоже могут не помочь, ведь могут быть Lost update, 
а если поставить serializable, то производительность БД может сильно упасть
Я использовал один запрос, вохможно бизнес логика ушла в БД, но это производительнее.

```sql
UPDATE wallets SET balance = balance + $1 WHERE id = $2 RETURNING balance
```

Postgres сам читает, прибавляет и пишет.

Для WITHDRAW нужно было различить две разные ошибки: кошелька нет и денег не хватает.
Я сделал через CTE, одним запросом.

Ещё добавил idempotency keys, чтобы повторные
запросы с тем же ключом не задвоит операцию даже при конкурентных retry.


## С какими проблемами столкнулся

При 1000 RPS на один кошелёк все запросы упираются в одну строку в таблице `wallets`.
Postgres берёт row-level exclusive lock, то есть эксклюзивную блокировку строки,
из-за которой остальные транзакции встают в очередь.

Через диагностику `pg_stat_activity` заметил,что:
[PG_ACTIVITY] active/Lock/transactionid=46  ← 46 из 50 коннектов ждут row-lock
[POOL] total=50 acquired=50 idle=0          ← пул полностью исчерпан

![Результаты нагрузочного тестирования](/loadtest/results/img.png)

### Результаты

| Сценарий                       | RPS  | p50   | p99   | 5xx |
|-------------------------------|------|-------|-------|-----|
| Single wallet, 100 RPS        | 100  | 6ms   | 20ms  | 0   |
| Single wallet, 1000 RPS       | ~261 | 9.4s  | 10s   | 5%  |
| Distributed, 100 wallets      | 1000 | 8ms   | 17ms  | 0   |
| Idempotency key, 200 RPS      | 200  | 5ms   | 9ms   | 0   |

## Неработающие решения

**Больше инстансов приложения** не помогут. Один кошелёк живёт в одной строке
одной БД. Три инстанса только увеличат очередь за той же строкой из-за блокировки.

**Реплики** не помогут. Все DEPOSIT/WITHDRAW это write-операции,
они идут только в master. Реплики разгружают только reads.

**Kafka** меняет синхронный контракт API на асинхронный. Как я понял, по ТЗ нужна синхронная обработка и в стеке нет Kafka.

## Варианты решения 

Источники которые изучил при исследовании проблемы:
- [How to handle hot rows](https://biweekly-engineering.beehiiv.com/p/high-throughput-systems-how-to-handle-hot-rows-biweekly-engineering-episode-39-f057) - эта статья особенно понравилась
- [Append-only event tables](https://cursa.app/en/page/modeling-append-only-event-tables-in-postgresql)
- [Reduce lock contention](https://oneuptime.com/blog/post/2026-01-25-reduce-lock-contention-postgresql/view)
- [Row Level Locks](https://www.postgresql.org/docs/current/explicit-locking.html#LOCKING-ROWS)
- [Idemp keys](https://brandur.org/idempotency-keys)
**Реализованные подходы:**

1. **Append-only db**: операции пишутся как INSERT,
   без UPDATE. 

2. **Single-writer actor per wallet**: каждому горячему кошельку выделяется
   отдельная горутина-актор. In memory, обработка через канал,
   в БД операции сбрасываются батчами.

3. **1 и 2 вместе**: actor держит баланс в памяти, пишет в append-only
   бд батчами, обновляет `wallets` для быстрого чтения.

Результаты в ветке [`feature/1000-real-RPS`](https://github.com/ffoky/highload-wallet-service/tree/feature/1000-real-RPS).
