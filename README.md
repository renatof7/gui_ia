# ssdai — Assistente Portátil de Decisão de Inferência (Local vs Groq)

[![CI](https://github.com/renatof7/gui_ia/actions/workflows/ci.yml/badge.svg)](https://github.com/renatof7/gui_ia/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/renatof7/gui_ia)](https://goreportcard.com/report/github.com/renatof7/gui_ia)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go 1.21+](https://img.shields.io/badge/Go-1.21%2B-00ADD8?logo=go)](https://golang.org)

CLI portátil em Go projetado para residir em um **SSD externo**, auxiliando desenvolvedores a decidirem de forma inteligente e preditiva entre executar tarefas de código com modelos de linguagem via **inferência local offline** (`llama-server` em CPU) ou **inferência em nuvem** (API de alta velocidade do Groq) integradas ao agente de código **OpenCode**.

---

## Sumário
- [Por que o ssdai existe?](#por-que-o-ssdai-existe)
- [Arquitetura do Sistema](#arquitetura-do-sistema)
- [Decisões de Design e Engenharia](#decisões-de-design-e-engenharia)
- [Estrutura do Diretório Portátil](#estrutura-do-diretório-portátil)
- [Instalação e Compilação Multi-Plataforma](#instalação-e-compilação-multi-plataforma)
- [Guia de Uso e Exemplos de Saída](#guia-de-uso-e-exemplos-de-saída)
  - [1. Calibração de Hardware (`calibrar`)](#1-calibração-de-hardware-calibrar)
  - [2. Estimativa de Tempo (`estimar`)](#2-estimativa-de-tempo-estimar)
  - [3. Inicialização e Decisão Interativa (`iniciar`)](#3-inicialização-e-decisão-interativa-iniciar)
  - [4. Registro e Aprendizado Contínuo (`registrar`)](#4-registro-e-aprendizado-contínuo-registrar)
- [Referência Completa de Comandos](#referência-completa-de-comandos)
- [Garantia de Qualidade e Testes](#garantia-de-qualidade-e-testes)
- [Licença](#licença)

---

## Por que o ssdai existe?

Em setups de desenvolvimento itinerantes — como um notebook moderno com CPU rápida (ex: Intel Core Ultra 7 240H com 16 GB RAM) sem GPU dedicada —, a execução local de LLMs pesados via CPU enfrenta um gargalo clássico: **a velocidade de processamento de contexto (Prompt t/s) degrada drasticamente conforme o tamanho do prompt cresce**.

Por outro lado, o uso de APIs ultrarrápidas na nuvem (Groq) oferece centenas de tokens por segundo, mas depende de conexão ativa com a internet e está sujeito a limites rigorosos de requisições e tokens por minuto (Rate Limits).

O `ssdai` resolve esse dilema:
1. **Mede o comportamento real do hardware** em múltiplos tamanhos de contexto (interpolação linear de Prompt t/s e Eval t/s).
2. **Calcula o tempo esperado de cada modo** antes de disparar o agente, alertando caso a tarefa estoure as quotas de tokens/minuto da API e necessite de tempo de espera.
3. **Oferece fallback automático** para modo offline se não houver internet.
4. **Gerencia o ciclo de vida do servidor local** (`llama-server`), iniciando o binário sob demanda e finalizando-o de forma limpa.
5. **Aprende com o histórico**: armazena métricas reais de tarefas passadas (`bugfix`, `feature`, `refactor`) e ajusta automaticamente as próximas projeções.

---

## Arquitetura do Sistema

```mermaid
flowchart TD
    subgraph SSD["SSD Externo Portátil"]
        CLI["CLI ssdai (main.go)"]
        CONF["config/perfil.json\nconfig/limites.json\nconfig/historico.jsonl"]
        MODELS["models/*.gguf"]
        BIN["bin/llama-server.exe\nbin/opencode.exe"]
    end

    subgraph Modos["Ambientes de Execução"]
        LOCAL["Modo Local (Offline)\nllama-server em CPU"]
        ONLINE["Modo Nuvem (Online)\nGroq API"]
    end

    CLI -->|Lê/Grava Atomicamente| CONF
    CLI -->|Inicia subprocesso sob demanda| BIN
    BIN -->|Carrega pesos| MODELS
    CLI -->|Benchmark & Execução| LOCAL
    CLI -->|Benchmark & Rate Limits| ONLINE
    CLI -->|Abre agente configurado| AGENT["OpenCode Agent"]
```

### Divisão de Pacotes Internos

- [`internal/perfil`](internal/perfil/): Gestão de caminhos relativos ao executável (`perfil.Raiz()`), leitura e persistência atômica via arquivo temporário + renomeação para `config/perfil.json` e `config/historico.jsonl`, além do algoritmo estatístico de ajuste histórico.
- [`internal/calibrar`](internal/calibrar/): Benchmarks empíricos contra o `llama-server` e Groq. Suporta múltiplos pontos de contexto (ex: 1000, 4000, 8000 tokens) e captura de cabeçalhos HTTP de Rate Limit (`x-ratelimit-*`).
- [`internal/estimar`](internal/estimar/): Algoritmo de interpolação linear para degradação de contexto em CPU, modelo probabilístico de rodadas em agentes de código, cálculo de penalidade por Rate Limit do Groq e ajuste baseado no histórico.
- [`internal/iniciar`](internal/iniciar/): Teste de conectividade com timeout curto, orquestração de subprocesso para o `llama-server` com polling de endpoint de `/health`, captura de sinais de encerramento (`SIGINT`/`SIGTERM`) e invocação do OpenCode com provider e modelo injetados.
- [`internal/router`](internal/router/): Motor de decisão para as **4 condições experimentais do Mestrado**: (1) Local Exclusivo, (2) Nuvem Exclusiva, (3) Regras Heurísticas Predefinidas (t/s + TPM + complexidade léxica) e (4) Roteamento Dinâmico Orientado por *In-Context Learning* (ICL) com demonstrações *few-shot* de `config/icl_exemplos.json`.
- [`internal/proxy`](internal/proxy/): Servidor Proxy HTTP compatível com a API OpenAI (`127.0.0.1:8088/v1/chat/completions`) com suporte a streaming SSE (`text/event-stream`) e resposta buffered, interceptando chamadas do OpenCode e despachando de forma transparente conforme a condição experimental ativa (`--condicao 1|2|3|4`).
- [`internal/benchmark`](internal/benchmark/): Motor automatizado de avaliação experimental sobre suítes reproduzíveis de tarefas (`config/dataset_benchmark.json`), verificando asserções de qualidade, calculando custo em USD, latência do roteador, latência total e gravando resultados estruturados em `.jsonl`.

---

## Decisões de Design e Engenharia

1. **Zero Dependências Externas (Go Puro 1.21+)**:
   Todo o projeto utiliza exclusivamente a biblioteca padrão do Go (`net/http`, `os/exec`, `encoding/json`, `sync`, etc.). Não há dependências em `vendor/`, `go.sum` pesado ou riscos de quebra de cadeia de suprimentos.
2. **100% Portátil e Agnóstico à Letra de Unidade**:
   Em sistemas operacionais como o Windows, a letra do drive externo muda constantemente (`D:`, `E:`, `F:`). O `ssdai` resolve dinamicamente seu diretório raiz inspecionando o caminho de seu próprio executável (`os.Executable()`), com suporte a sobrescrita via variável de ambiente `SSDAI_RAIZ`.
3. **Resiliência a Falhas de Energia (Escrita Atômica)**:
   Dispositivos de armazenamento removíveis estão sujeitos a desconexões acidentais. Todas as operações de escrita (`perfil.json`, `historico.jsonl`) utilizam o padrão de gravação em arquivo temporário com `fsync` seguido de substituição atômica (`os.Rename`), prevenindo corrupção de arquivos.
4. **Isolamento Estrito de Segredos**:
   A chave de API (`GROQ_API_KEY`) é obtida estritamente de variáveis de ambiente. O `ssdai` **nunca grava chaves em disco nem as exibe em logs ou saídas de debug**.
5. **Degradação de Contexto em CPU (Interpolação Linear)**:
   Diferente de GPUs dedicadas onde a taxa de processamento de prompt se mantém alta, em inferência via CPU a velocidade de ingestão de contexto cai sensivelmente conforme o tamanho da janela aumenta. O `ssdai` armazena pontos de calibração em múltiplos tamanhos e interpola a velocidade exata para o tamanho estimado.
6. **Ajuste Bayesiano/Estatístico por Tipo de Tarefa**:
   Ao acumular 3 ou mais tarefas de um mesmo tipo (ex: `bugfix`), o `ssdai` substitui os parâmetros teóricos de saída e número de rodadas pela média empírica do desenvolvedor, exibindo o desvio percentual médio observado.

---

## Estrutura do Diretório Portátil

```text
D:\ (ou ponto de montagem do SSD)
├── bin/
│   ├── ssdai.exe                 # Executável compilado
│   ├── llama-server.exe          # Binário do llama.cpp
│   └── opencode.exe              # Agente de código
├── config/
│   ├── perfil.json               # Métricas calibradas de hardware
│   ├── limites.json              # Quotas e limites do Groq
│   ├── local.json                # Configuração do modelo e contexto local
│   └── historico.jsonl           # Histórico de execuções reais
├── models/
│   └── qwen2.5-coder-3b-instruct-q4_k_m.gguf
├── projetos/                     # Repositórios e workspaces
└── docs/                         # Manuais e documentações offline
```

---

## Instalação e Compilação Multi-Plataforma

### Compilação Rápida com PowerShell (`build.ps1`)

O repositório inclui o script [`build.ps1`](build.ps1) pronto para compilação cruzada:

```powershell
# Compilar para todas as plataformas (Windows, Linux e macOS amd64/arm64)
.\build.ps1 -Target all

# Compilar apenas para a plataforma local (Windows)
.\build.ps1 -Target windows
```

### Compilação Manual via Go CLI

```bash
# Windows (x64)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ssdai.exe .

# Linux (x64)
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ssdai-linux-amd64 .

# macOS (Apple Silicon M1/M2/M3/M4)
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ssdai-darwin-arm64 .
```

---

## Guia de Uso e Exemplos de Saída

### 1. Calibração de Hardware (`calibrar`)

Executa benchmarks empíricos contra os endpoints local e da nuvem:

```powershell
# Calibrar local e Groq com múltiplos pontos de contexto
.\bin\ssdai.exe calibrar --tamanhos 1000,4000,8000
```

**Exemplo de Saída:**
```text
=== Calibrando Modo Local (http://localhost:8080) ===
Modelo: qwen2.5-coder-3b-instruct-q4_k_m.gguf
  [Ponto 1/3] Contexto: 1000 tokens
    Prompt: 38.45 t/s | Geracao: 11.20 t/s
  [Ponto 2/3] Contexto: 4000 tokens
    Prompt: 21.10 t/s | Geracao: 10.85 t/s
  [Ponto 3/3] Contexto: 8000 tokens
    Prompt: 12.30 t/s | Geracao: 10.40 t/s

=== Calibrando Modo Groq (https://api.groq.com/openai/v1) ===
Modelo: openai/gpt-oss-20b
  Prompt: 450.20 t/s | Geracao: 285.40 t/s
  Rate Limits detectados:
    Restante de requisicoes: 14.398 req
    Restante de tokens: 5.980.200 tokens
    Reset de requisicoes: 1.2s

Perfil salvo com sucesso em D:\config\perfil.json
```

---

### 2. Estimativa de Tempo (`estimar`)

Projeta o tempo de execução considerando tamanho do prompt, geração esperada e rodadas do agente:

```powershell
.\bin\ssdai.exe estimar --prompt 4000 --saida 600 --rodadas 3 --tipo bugfix
```

**Exemplo de Saída:**
```text
=== Estimativa de Tempo para Tarefa ===
Parametros: Prompt=4000 tokens, Saida=600 tokens, Rodadas=3
Ajuste Historico (tipo: bugfix, 5 registros encontrados):
  - Saida ajustada para 450 tokens (media real)
  - Rodadas ajustadas para 2 (media real)
  - Desvio medio observado anteriormente: +4.2%

Modo Local (llama-server CPU):
  Prompt: 21.10 t/s (interpolado para 4000 tokens)
  Geracao: 10.85 t/s
  Tempo estimado: 1m 24s (84.1s)

Modo Groq (Nuvem):
  Prompt: 450.20 t/s | Geracao: 285.40 t/s
  Tempo de inferencia: 4.8s
  Limite de TPM: 6000 TPM | Demanda da tarefa: 8900 tokens
  Aviso: Estouro de rate limit! Adicionando espera de 29s
  Tempo total estimado: 33.8s

Recomendacao: Modo Groq e 2.5x mais rapido para esta tarefa.
```

---

### 3. Inicialização e Decisão Interativa (`iniciar`)

Exibe as estimativas, testa a conectividade e gerencia os serviços necessários:

```powershell
.\bin\ssdai.exe iniciar --prompt 2500 --tipo refactor
```

**Exemplo de Saída:**
```text
=== Decisao de Execucao (OpenCode) ===
Estimativa:
  [1] Local (CPU): 42s
  [2] Groq (Nuvem): 5s (Conexao OK)

Escolha o modo desejado [1 ou 2]: 1

[Modo Local Selecionado]
Verificando llama-server em http://127.0.0.1:8080/health...
Servidor offline. Iniciando bin\llama-server.exe como subprocesso...
Aguardando inicializacao do modelo... Pronto!
Iniciando OpenCode com provedor local...
```

---

### 4. Registro e Aprendizado Contínuo (`registrar`)

Após concluir uma tarefa no agente, registre as métricas reais para aprimorar o modelo preditivo:

```powershell
.\bin\ssdai.exe registrar --tipo bugfix --modo local --tempo 1m15s --prompt 3800 --saida 420 --rodadas 2
```

**Exemplo de Saída:**
```text
Tarefa registrada com sucesso em D:\config\historico.jsonl!
Desvio da estimativa para esta execucao: -3.8%
Total de tarefas registradas do tipo 'bugfix': 6
```

---

## Referência Completa de Comandos

| Comando | Flags Principais | Descrição |
| :--- | :--- | :--- |
| `calibrar` | `--url-local`, `--modelo-groq`, `--tamanhos`, `--debug` | Mede velocidade do hardware local e da nuvem e salva `config/perfil.json`. |
| `estimar` | `--prompt`, `--saida`, `--rodadas`, `--tipo`, `--debug` | Projeta o tempo em cada modo com interpolação de contexto e histórico. |
| `iniciar` | `--prompt`, `--saida`, `--rodadas`, `--tipo`, `--debug` | Menu interativo de seleção de inferência, fallback e inicialização do OpenCode. |
| `registrar` | `--tipo`, `--modo`, `--tempo`, `--prompt`, `--saida`, `--rodadas` | Salva o tempo real da tarefa em `config/historico.jsonl` para auto-ajuste. |
| `rotear` | `--politica`, `--tarefa`, `--tokens`, `--url-roteador` | Avalia uma tarefa sob uma política (`local`, `nuvem`, `heuristico`, `icl`). |
| `proxy` | `--endereco`, `--condicao`, `--url-local`, `--url-nuvem` | Sobe o servidor Proxy HTTP OpenAI-Compatible (`127.0.0.1:8088/v1`). |
| `benchmark` | `--dataset`, `--condicao`, `--saida`, `--url-local`, `--url-nuvem` | Executa o benchmark científico nas condições `1`, `2`, `3`, `4` ou `all`. |

---

## Garantia de Qualidade e Testes

O projeto segue padrões estritos de qualidade:
- **100% dos testes unitários usam mocks em memória** (`httptest` e transportes customizados), garantindo que os testes executem mesmo em ambientes sem conectividade de rede ou permissões de socket restritas.
- **Validação estrita**:
  ```powershell
  go fmt ./...
  go vet ./...
  go test -v -race ./...
  ```

---

## Licença

Distribuído sob a licença **MIT**. Consulte [`LICENSE`](LICENSE) para mais detalhes.
