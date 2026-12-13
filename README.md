# truscheck

Минимальный Go HTTP-сервис с проверкой состояния.

## Запуск

```powershell
go run .
```

По умолчанию сервер слушает адрес `:5000`.

## Переменные окружения

| Переменная | Описание | Значение по умолчанию |
|---|---|---|
| `HTTP_ADDR` | Адрес HTTP-сервера в формате `host:port` | `:5000` |
| `LOG_LEVEL` | Уровень логирования: `DEBUG`, `INFO`, `WARN`, `ERROR` | `INFO` |

Пример настройки в PowerShell:

```powershell
$env:HTTP_ADDR = "127.0.0.1:8080"
$env:LOG_LEVEL = "DEBUG"
go run .
```

## Проверка

```powershell
curl.exe -i http://localhost:5000/health
go test ./...
```

`GET /health` возвращает `200 OK` и `Ok`.

Неизвестный путь возвращает `404 Not Found`, неподдерживаемый HTTP-метод — `405 Method Not Allowed`.