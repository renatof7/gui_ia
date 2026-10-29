# OpenCode CLI

## Descrição
O OpenCode é o agente de código executado via CLI no SSD.

## Configuração de Provedor
O OpenCode aceita opções de provedor de modelo de linguagem:
- Modo Local:
  - Base URL: `http://127.0.0.1:8080/v1`
  - Modelo: Configurado em `config/local.json`
- Modo Groq:
  - Base URL: `https://api.groq.com/openai/v1`
  - Chave: `$GROQ_API_KEY`
  - Modelo: Configurado via flag ou perfil
