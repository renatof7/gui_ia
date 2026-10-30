# OpenCode CLI

## Descrição
O OpenCode é o agente de código executado via CLI no SSD.
O executável fica tipicamente em `bin/opencode.exe` ou no PATH do sistema.

## Invocação via CLI

O OpenCode suporta as seguintes variáveis de ambiente e flags:

### Modo Local (llama-server)
Variáveis de ambiente:
- `OPENAI_BASE_URL=http://127.0.0.1:8080/v1`
- `OPENAI_API_KEY=local`

Ou argumentos de linha de comando:
```cmd
opencode --base-url http://127.0.0.1:8080/v1 --model <modelo_local>
```

### Modo Groq
Variáveis de ambiente:
- `OPENAI_BASE_URL=https://api.groq.com/openai/v1`
- `OPENAI_API_KEY=$GROQ_API_KEY`
- `GROQ_API_KEY=$GROQ_API_KEY`

Ou argumentos de linha de comando:
```cmd
opencode --base-url https://api.groq.com/openai/v1 --model <modelo_groq>
```
