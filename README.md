# ssdai - Assistente Portátil de Decisão de Inferência (Local vs Groq)

CLI portátil para ambientes móveis em SSD externo, estimando tempos de inferência para uso com agente de código (OpenCode) comparando inferência local (llama-server em CPU) e nuvem (Groq).

## Estrutura
- `bin/`: Executáveis e ferramentas portáteis.
- `models/`: Modelos GGUF locais.
- `config/`: Arquivos de perfil, histórico e limites de taxa.
- `projetos/`: Diretório de workspaces de trabalho.
- `docs/`: Documentação de referência.
- `internal/`: Pacotes internos Go (`perfil`, `calibrar`, `estimar`).
