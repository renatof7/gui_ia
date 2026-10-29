# llama-server (llama.cpp)

## Execução
O executável fica em `bin/llama-server.exe`.
Exemplo de comando:
```cmd
bin\llama-server.exe -m models\modelo.gguf -c 4096 --port 8080 --host 127.0.0.1
```

## Endpoints

### Health check
- `GET http://127.0.0.1:8080/health`
Retorno HTTP 200:
```json
{
  "status": "ok"
}
```
Se estiver carregando o modelo, HTTP 503:
```json
{
  "status": "loading model"
}
```

### Completions (API nativa)
- `POST http://127.0.0.1:8080/completion`
Cabeçalho: `Content-Type: application/json`

Corpo da requisição:
```json
{
  "prompt": "Escreva uma função em Go...",
  "n_predict": 128,
  "temperature": 0.0
}
```

Resposta HTTP 200:
```json
{
  "content": "func exemplo() {}",
  "timings": {
    "prompt_n": 100,
    "prompt_ms": 500.0,
    "prompt_per_second": 200.0,
    "predicted_n": 50,
    "predicted_ms": 2500.0,
    "predicted_per_second": 20.0
  }
}
```

### OpenAI Compatible (Chat Completions)
- `POST http://127.0.0.1:8080/v1/chat/completions`
```json
{
  "messages": [
    {"role": "user", "content": "Olá"}
  ],
  "max_tokens": 128
}
```
Retorno inclui objeto `usage` e `timings` (caso habilitado no servidor).
