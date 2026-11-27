# ssdai — Portable LLM Inference Decision Assistant (Local vs Cloud)

[![CI](https://github.com/renatof7/gui_ia/actions/workflows/ci.yml/badge.svg)](https://github.com/renatof7/gui_ia/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/renatof7/gui_ia)](https://goreportcard.com/report/github.com/renatof7/gui_ia)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go 1.21+](https://img.shields.io/badge/Go-1.21%2B-00ADD8?logo=go)](https://golang.org)

A portable Go CLI designed to live on an **external SSD**, helping developers decide intelligently and predictively whether to run coding tasks with language models via **offline local inference** (`llama-server` on CPU) or **cloud inference** (Groq's high-speed API), integrated with the **OpenCode** coding agent.

It routes coding-agent tasks between a local model (`qwen2.5-coder-3b-instruct`) and the cloud (`openai/gpt-oss-20b` on Groq) across 6 experimental conditions: heuristics, in-context learning (few-shot), cascade and a token-budget gate (TPM / TPD). Evaluation is reproducible: JSONL results plus a metadata sidecar with dataset hash and seed, USD cost accounting and agreement with human labels.

---

## Contents
- [Why ssdai exists](#why-ssdai-exists)
- [System architecture](#system-architecture)
- [Design and engineering decisions](#design-and-engineering-decisions)
- [Portable directory structure](#portable-directory-structure)
- [Installation and multi-platform build](#installation-and-multi-platform-build)
- [Usage guide and sample output](#usage-guide-and-sample-output)
  - [1. Hardware calibration (`calibrar`)](#1-hardware-calibration-calibrar)
  - [2. Time estimation (`estimar`)](#2-time-estimation-estimar)
  - [3. Startup and interactive decision (`iniciar`)](#3-startup-and-interactive-decision-iniciar)
  - [4. Recording and continuous learning (`registrar`)](#4-recording-and-continuous-learning-registrar)
- [Full command reference](#full-command-reference)
- [Quality assurance and tests](#quality-assurance-and-tests)
- [License](#license)

---

## Why ssdai exists

In itinerant development setups — such as a modern laptop with a fast CPU (e.g. Intel Core Ultra 7 240H with 16 GB RAM) and no dedicated GPU — running heavy LLMs locally on CPU hits a classic bottleneck: **prompt-processing speed (Prompt t/s) degrades sharply as prompt size grows**.

Cloud APIs (Groq), on the other hand, offer hundreds of tokens per second, but depend on an active internet connection and are subject to strict request and token-per-minute rate limits.

`ssdai` resolves this dilemma:
1. **Measures the hardware's real behavior** across multiple context sizes (linear interpolation of Prompt t/s and Eval t/s).
2. **Calculates the expected time of each mode** before launching the agent, warning if the task would exceed the API's tokens-per-minute quotas and need waiting time.
3. **Offers automatic fallback** to offline mode when there is no internet.
4. **Manages the local server lifecycle** (`llama-server`), starting the binary on demand and shutting it down cleanly.
5. **Learns from history**: it stores real metrics from past tasks (`bugfix`, `feature`, `refactor`) and automatically adjusts future projections.

---

## System architecture

```mermaid
flowchart TD
    subgraph SSD["Portable External SSD"]
        CLI["CLI ssdai (main.go)"]
        CONF["config/perfil.json\nconfig/limites.json\nconfig/historico.jsonl"]
        MODELS["models/*.gguf"]
        BIN["bin/llama-server.exe\nbin/opencode.exe"]
    end

    subgraph Modes["Execution Environments"]
        LOCAL["Local Mode (Offline)\nllama-server on CPU"]
        ONLINE["Cloud Mode (Online)\nGroq API"]
    end

    CLI -->|Reads/Writes Atomically| CONF
    CLI -->|Starts subprocess on demand| BIN
    BIN -->|Loads weights| MODELS
    CLI -->|Benchmark & Execution| LOCAL
    CLI -->|Benchmark & Rate Limits| ONLINE
    CLI -->|Opens configured agent| AGENT["OpenCode Agent"]
```

### Internal package layout

- [`internal/perfil`](internal/perfil/): manages paths relative to the executable (`perfil.Raiz()`), atomic read/write via temp file + rename for `config/perfil.json` and `config/historico.jsonl`, plus the statistical history-adjustment algorithm.
- [`internal/calibrar`](internal/calibrar/): empirical benchmarks against `llama-server` and Groq. Supports multiple context points (e.g. 1000, 4000, 8000 tokens) and captures rate-limit HTTP headers (`x-ratelimit-*`).
- [`internal/estimar`](internal/estimar/): linear interpolation for CPU context degradation, a probabilistic model of coding-agent rounds, Groq rate-limit wait penalties and history-based adjustment.
- [`internal/iniciar`](internal/iniciar/): connectivity test with a short timeout, subprocess orchestration for `llama-server` with `/health` endpoint polling, graceful shutdown on `SIGINT`/`SIGTERM`, and launching OpenCode with the provider and model injected.
- [`internal/router`](internal/router/): decision engine across the **6 experimental conditions**: (1) local-only, (2) cloud-only, (3) predefined heuristic rules (t/s + TPM + lexical complexity), (4) dynamic in-context learning (ICL) routing with few-shot demonstrations from `config/icl_exemplos.json`, (5) cascade, and (6) a token-budget gate (TPM / TPD).
- [`internal/proxy`](internal/proxy/): OpenAI-compatible HTTP proxy server (`127.0.0.1:8088/v1/chat/completions`) with SSE streaming (`text/event-stream`) and buffered responses, intercepting OpenCode calls and dispatching them transparently according to the active experimental condition (`--condicao`).
- [`internal/benchmark`](internal/benchmark/): automated experimental evaluation engine over reproducible task suites (`config/dataset_benchmark.json`), checking quality assertions, calculating USD cost, router latency and total latency, and writing structured results to `.jsonl`.

---

## Design and engineering decisions

1. **Zero external dependencies (pure Go 1.21+)**: the project uses only the Go standard library (`net/http`, `os/exec`, `encoding/json`, `sync`, etc.). No heavy `vendor/` or `go.sum`, and no supply-chain breakage risk.
2. **100% portable and drive-letter agnostic**: on operating systems such as Windows, the external drive letter changes constantly (`D:`, `E:`, `F:`). `ssdai` resolves its root directory dynamically by inspecting its own executable path (`os.Executable()`), with an override via the `SSDAI_RAIZ` environment variable.
3. **Power-failure resilience (atomic writes)**: removable storage is subject to accidental disconnection. All writes (`perfil.json`, `historico.jsonl`) use temp-file write with `fsync` followed by atomic replacement (`os.Rename`), preventing file corruption.
4. **Strict secret isolation**: the API key (`GROQ_API_KEY`) is read strictly from environment variables. `ssdai` **never writes keys to disk and never shows them in logs or debug output**.
5. **CPU context degradation (linear interpolation)**: unlike dedicated GPUs, where prompt-processing speed stays high, CPU inference prompt-ingestion speed drops noticeably as the context window grows. `ssdai` stores calibration points at multiple sizes and interpolates the exact speed for the estimated size.
6. **Statistical adjustment by task type**: once 3 or more tasks of the same type (e.g. `bugfix`) have accumulated, `ssdai` replaces the theoretical output and round-count parameters with the developer's empirical averages, showing the average observed deviation.

---

## Portable directory structure

```text
D:\ (or SSD mount point)
├── bin/
│   ├── ssdai.exe                 # Compiled executable
│   ├── llama-server.exe          # llama.cpp binary
│   └── opencode.exe              # Coding agent
├── config/
│   ├── perfil.json               # Calibrated hardware metrics
│   ├── limites.json              # Groq quotas and limits
│   ├── local.json                # Local model and context configuration
│   └── historico.jsonl           # History of real executions
├── models/
│   └── qwen2.5-coder-3b-instruct-q4_k_m.gguf
├── projetos/                     # Repositories and workspaces
└── docs/                         # Offline manuals and documentation
```

---

## Installation and multi-platform build

### Quick build with PowerShell (`build.ps1`)

The repository includes a [`build.ps1`](build.ps1) script ready for cross-compilation:

```powershell
# Build for all platforms (Windows, Linux and macOS amd64/arm64)
.\build.ps1 -Target all

# Build only for the local platform (Windows)
.\build.ps1 -Target windows
```

### Manual build with the Go CLI

```bash
# Windows (x64)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ssdai.exe .

# Linux (x64)
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ssdai-linux-amd64 .

# macOS (Apple Silicon M1/M2/M3/M4)
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ssdai-darwin-arm64 .
```

---

## Usage guide and sample output

### 1. Hardware calibration (`calibrar`)

Runs empirical benchmarks against the local and cloud endpoints:

```powershell
# Calibrate local and Groq with multiple context points
.\bin\ssdai.exe calibrar --tamanhos 1000,4000,8000
```

**Sample output:**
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

### 2. Time estimation (`estimar`)

Projects execution time considering prompt size, expected generation and agent rounds:

```powershell
.\bin\ssdai.exe estimar --prompt 4000 --saida 600 --rodadas 3 --tipo bugfix
```

**Sample output:**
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

### 3. Startup and interactive decision (`iniciar`)

Shows the estimates, tests connectivity and manages the required services:

```powershell
.\bin\ssdai.exe iniciar --prompt 2500 --tipo refactor
```

**Sample output:**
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

### 4. Recording and continuous learning (`registrar`)

After finishing a task in the agent, record the real metrics to improve the predictive model:

```powershell
.\bin\ssdai.exe registrar --tipo bugfix --modo local --tempo 1m15s --prompt 3800 --saida 420 --rodadas 2
```

**Sample output:**
```text
Tarefa registrada com sucesso em D:\config\historico.jsonl!
Desvio da estimativa para esta execucao: -3.8%
Total de tarefas registradas do tipo 'bugfix': 6
```

---

## Full command reference

| Command | Main flags | Description |
| :--- | :--- | :--- |
| `calibrar` | `--url-local`, `--modelo-groq`, `--tamanhos`, `--debug` | Measures local hardware and cloud speed and saves `config/perfil.json`. |
| `estimar` | `--prompt`, `--saida`, `--rodadas`, `--tipo`, `--debug` | Projects the time in each mode with context interpolation and history. |
| `iniciar` | `--prompt`, `--saida`, `--rodadas`, `--tipo`, `--debug` | Interactive inference-mode selection menu, fallback and OpenCode startup. |
| `registrar` | `--tipo`, `--modo`, `--tempo`, `--prompt`, `--saida`, `--rodadas` | Saves the task's real time in `config/historico.jsonl` for self-adjustment. |
| `rotear` | `--politica`, `--tarefa`, `--tokens`, `--url-roteador` | Evaluates a task under a policy (`local`, `nuvem`, `heuristico`, `icl`). |
| `proxy` | `--endereco`, `--condicao`, `--url-local`, `--url-nuvem` | Starts the OpenAI-compatible HTTP proxy server (`127.0.0.1:8088/v1`). |
| `benchmark` | `--dataset`, `--condicao`, `--saida`, `--url-local`, `--url-nuvem` | Runs the benchmark across the experimental conditions and writes JSONL results. |

---

## Quality assurance and tests

The project follows strict quality standards:
- **100% of unit tests use in-memory mocks** (`httptest` and custom transports), so tests run even in environments without network connectivity or with restricted socket permissions.
- **Strict validation**:
  ```powershell
  go fmt ./...
  go vet ./...
  go test -v -race ./...
  ```

---

## License

Distributed under the **MIT** license. See [`LICENSE`](LICENSE) for details.
