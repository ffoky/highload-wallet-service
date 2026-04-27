# Highload Wallet Service - Actor Mode

Ветка с реализацией actor-модели для достижения 1000 RPS на один кошелёк.
README в основной ветке (`master`) описывает проблему и почему классический подход упирается в ~200 RPS.

Такое я реализовывал впервые. Идею взял [отсюда](https://biweekly-engineering.beehiiv.com/p/high-throughput-systems-how-to-handle-hot-rows-biweekly-engineering-episode-39-f057) —
сам бы не додумался, хотя думал в сторону in-memory кэша и слышал про append-only подход.
Долго отлаживал, изучал как это работает изнутри, и вот к какому результату пришёл.
Не заявляю что решение идеальное, но нагрузочные тесты показывают что оно рабочее.

Буду рад обратной связи!


## Запуск

Миграции запустятся сами если запустить docker compose 

```shell
STORAGE_MODE=default make up

STORAGE_MODE=actor make up
```

```shell
make test        
make loadtest    # нагрузочные тесты 
```

## Суть идеи

Вместо конкурентных UPDATE в Postgres каждому часто-используемому кошельку выделяется
отдельная горутина-актор. Операции выстраиваются в очередь через канал и применяются
к балансу в памяти последовательно. В Postgres пишем батчами каждые 10ms.

## Архитектура
```
internal/
├── application/
│   └── wallet_actor.go      - WalletActorService
├── infrastructure/
│   ├── actor/
│   │   ├── wallet_actor.go  - горутина-актор, работа с операциями
│   │   └── registry.go      - реестр акторов, создание/удаление
│   └── postgres/
│       └── ledger_repository.go - запись батчами в БД
└── domain/
└── ledger_entry.go      - запись об операции
```

**Переключение между режимами** через `STORAGE_MODE` в `config.env`.

## Схема БД

Добавлена таблица `ledger_entries` - append-only лог операций:

```sql
CREATE TABLE ledger_entries (
    id              BIGSERIAL   PRIMARY KEY,
    wallet_id       UUID        NOT NULL REFERENCES wallets(id),
    amount          BIGINT      NOT NULL,
    operation_type  TEXT        NOT NULL,
    idempotency_key UUID        NOT NULL UNIQUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

Нужна для защиты от дублей при retry flush: если актор упадёт и при рестарте 
попытается отправить тот же батч повтроно, idemptotency key не допустит дубли.
А так же история операция благодаря этой таблице сохраняется.

`wallets.balance` остаётся - актор обновляет его при каждом flush как снапшот
для быстрого `LoadBalance` при старте актора.


## Результаты

| Сценарий                             | RPS  | p50    | p99    | Success |
|--------------------------------------|------|--------|--------|---------|
| Default, 300 RPS, 1 wallet           | ~224 | 2.4s   | 3.4s   | 100%    |
| Actor, 300 RPS, 1 wallet             | 300  | 5ms    | 41ms   | 100%    |
| Actor, 1000 RPS, 1 wallet (same key) | 1000 | 0.6ms  | 1.3ms  | 100%    |
| Actor, 1000 RPS, 1 wallet (unique)   | 1000 | 5ms    | 75ms   | 100%    |

**p50 улучшился в 480 раз** при той же нагрузке (2.4s -> 5ms).

Пул коннектов при actor-режиме:
[POOL] total=11 acquired=1 idle=10   <- используется 1 коннект из 11

Против default при перегрузке:
[POOL] total=50 acquired=50 idle=0   <- пул полностью исчерпан

## Минусы 

Между ответом клиенту и записью в БД существует окно ~10ms.
При падении процесса операции в этом окне теряются.
Ну и неочевидная идея и сложная реализация

## Источники

- [Hot rows в PostgreSQL](https://biweekly-engineering.beehiiv.com/p/high-throughput-systems-how-to-handle-hot-rows-biweekly-engineering-episode-39-f057)
- [Mechanical Sympathy - single-writer principle](https://martinfowler.com/articles/mechanical-sympathy-principles.html)
- [Append-only event tables](https://cursa.app/en/page/modeling-append-only-event-tables-in-postgresql)
- [Idempotency keys](https://brandur.org/idempotency-keys)