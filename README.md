# truscheck

Минимальный Go HTTP-сервис с проверкой состояния.

## Запуск

```powershell
go run .
```

Сервер слушает порт `5000`.

## Проверка

```powershell
curl.exe -i http://localhost:5000/health
go test ./...
```

`GET /health` возвращает `200 OK` и `Ok`. Неизвестный путь возвращает `404`, неподдерживаемый метод — `405`.
