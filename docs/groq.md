# Groq API (OpenAI Compatible)

## Autenticação
A chave de API deve ser passada exclusivamente via variável de ambiente `GROQ_API_KEY`.
Nunca salvar a chave em disco ou log.
Cabeçalho:
`Authorization: Bearer $GROQ_API_KEY`

## Base URL
Endpoint padrão: `https://api.groq.com/openai/v1/chat/completions`

## Requisição
Método: `POST`
Cabeçalho: `Content-Type: application/json`

Corpo da requisição:
```json
{
  "model": "llama-3.1-8b-instant",
  "messages": [
    {
      "role": "user",
      "content": "Olá"
    }
  ],
  "max_tokens": 128
}
```

## Resposta (HTTP 200)
```json
{
  "id": "chatcmpl-uuid",
  "choices": [
    {
      "message": {
        "role": "assistant",
        "content": "Olá! Como posso ajudar?"
      }
    }
  ],
  "usage": {
    "prompt_tokens": 10,
    "completion_tokens": 8,
    "total_tokens": 18,
    "prompt_time": 0.003,
    "completion_time": 0.012,
    "total_time": 0.015
  }
}
```
*Atenção:* Os campos `prompt_time`, `completion_time` e `total_time` dentro de `usage` representam segundos. Em alguns casos ou proxies compatíveis, esses campos de tempo internos podem estar ausentes. Quando ausentes, a medição deve recorrer ao tempo total de relógio (wall-clock) da requisição HTTP.

## Cabeçalhos de Rate Limit
A Groq retorna nos cabeçalhos HTTP:
- `x-ratelimit-limit-requests`
- `x-ratelimit-limit-tokens`
- `x-ratelimit-remaining-requests`
- `x-ratelimit-remaining-tokens`
- `x-ratelimit-reset-requests`
- `x-ratelimit-reset-tokens`
