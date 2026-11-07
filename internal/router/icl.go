package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ssdai/internal/perfil"
)

// ExemploICL representa uma demonstração contextual (few-shot) usada pelo RoteadorICL
// para orientar a decisão de encaminhamento sem atualizar os pesos do modelo (Brown et al., 2020).
type ExemploICL struct {
	Categoria      string  `json:"categoria"`       // ex: "interpretacao", "extracao_transformacao", "planejamento", "uso_ferramentas"
	Tarefa         string  `json:"tarefa"`          // enunciado representativo da solicitação
	ContextoTokens int     `json:"contexto_tokens"` // tamanho estimado do contexto de entrada
	Destino        string  `json:"destino"`         // "local" ou "nuvem"
	Confianca      float64 `json:"confianca"`       // 0.0 a 1.0
	Motivo         string  `json:"motivo"`          // justificativa do encaminhamento
}

// OpcoesICL configura o comportamento do Roteador Orientado por In-Context Learning (Condição 4).
type OpcoesICL struct {
	// Endpoint HTTP do modelo roteador (padrão: http://127.0.0.1:8080/completion)
	URLRoteador string
	// Modelo utilizado caso o endpoint seja compatível com OpenAI (/v1/chat/completions)
	ModeloRoteador string
	// Exemplos few-shot em memória (se vazio, carrega de config/icl_exemplos.json ou usa os padrões)
	Exemplos []ExemploICL
	// TokensMaxSaida limita a geração do veredito JSON pelo roteador (padrão: 96)
	TokensMaxSaida int
	// HTTPClient permite injetar mocks em testes unitários (padrão: timeout de 30s)
	HTTPClient *http.Client
	// FallbackRouter opcional acionado caso o LLM roteador esteja indisponível ou gere JSON inválido
	FallbackRouter Router
}

// RoteadorICL implementa a Condição Experimental 4: Roteamento Dinâmico Orientado por In-Context Learning.
type RoteadorICL struct {
	opts OpcoesICL
}

// CaminhoExemplosICL retorna o caminho portátil de config/icl_exemplos.json.
func CaminhoExemplosICL() string {
	return filepath.Join(perfil.Raiz(), "config", "icl_exemplos.json")
}

// ExemplosICLPadrao retorna o conjunto canônico de demonstrações few-shot cobrindo as
// quatro categorias de tarefas agênticas definidas na metodologia do Mestrado.
func ExemplosICLPadrao() []ExemploICL {
	return []ExemploICL{
		{
			Categoria:      "interpretacao",
			Tarefa:         "Reescreva o texto a seguir em formato de lista numerada com no máximo 3 itens objetivos.",
			ContextoTokens: 180,
			Destino:        DestinoLocal,
			Confianca:      0.92,
			Motivo:         "interpretação de instrução direta e formatação simples em etapa única",
		},
		{
			Categoria:      "extracao_transformacao",
			Tarefa:         "Extraia nome, e-mail e cargo do texto abaixo e converta para um objeto JSON plano.",
			ContextoTokens: 350,
			Destino:        DestinoLocal,
			Confianca:      0.88,
			Motivo:         "extração e transformação estruturada curta compatível com modelo local de menor custo",
		},
		{
			Categoria:      "planejamento",
			Tarefa:         "Elabore um plano passo a passo de migração de banco de dados em produção com análise de riscos, rollback e validação entre etapas.",
			ContextoTokens: 1600,
			Destino:        DestinoNuvem,
			Confianca:      0.94,
			Motivo:         "planejamento multi-etapas com dependências lógicas e análise crítica exige modelo de maior capacidade",
		},
		{
			Categoria:      "uso_ferramentas",
			Tarefa:         "Analise os logs de erro, selecione a ferramenta de diagnóstico adequada (buscar_codigo, executar_teste ou consultar_metricas) e encadeie os argumentos JSON para isolar a falha.",
			ContextoTokens: 1400,
			Destino:        DestinoNuvem,
			Confianca:      0.91,
			Motivo:         "orquestração agêntica e uso de ferramentas em ambiente de teste requer alta precisão de raciocínio",
		},
	}
}

// CarregarExemplosICL lê os exemplos de config/icl_exemplos.json ou retorna os exemplos padrão
// caso o arquivo ainda não exista no SSD.
func CarregarExemplosICL() ([]ExemploICL, error) {
	caminho := CaminhoExemplosICL()
	dados, err := os.ReadFile(caminho)
	if err != nil {
		if os.IsNotExist(err) {
			return ExemplosICLPadrao(), nil
		}
		return nil, fmt.Errorf("erro ao ler exemplos ICL em %s: %w", caminho, err)
	}

	var exemplos []ExemploICL
	if err := json.Unmarshal(dados, &exemplos); err != nil {
		return nil, fmt.Errorf("JSON inválido em %s: %w", caminho, err)
	}
	if len(exemplos) == 0 {
		return ExemplosICLPadrao(), nil
	}
	return exemplos, nil
}

// SalvarExemplosICL grava a lista de exemplos few-shot de forma atômica (arquivo temporário + fsync + rename).
func SalvarExemplosICL(exemplos []ExemploICL) error {
	if len(exemplos) == 0 {
		return errors.New("lista de exemplos ICL não pode ser vazia")
	}

	caminho := CaminhoExemplosICL()
	dir := filepath.Dir(caminho)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("falha ao criar diretório %s: %w", dir, err)
	}

	tmpFile, err := os.CreateTemp(dir, "icl-exemplos-*.tmp")
	if err != nil {
		return fmt.Errorf("falha ao criar arquivo temporário para exemplos ICL: %w", err)
	}
	tmpName := tmpFile.Name()

	sucesso := false
	defer func() {
		if !sucesso {
			_ = os.Remove(tmpName)
		}
	}()

	dados, err := json.MarshalIndent(exemplos, "", "  ")
	if err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao serializar exemplos ICL: %w", err)
	}

	if _, err := tmpFile.Write(dados); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao escrever exemplos ICL no arquivo temporário: %w", err)
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao sincronizar exemplos ICL em disco: %w", err)
	}

	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("falha ao fechar arquivo temporário de exemplos ICL: %w", err)
	}

	if err := os.Rename(tmpName, caminho); err != nil {
		return fmt.Errorf("falha ao renomear arquivo temporário para %s: %w", caminho, err)
	}

	sucesso = true
	return nil
}

// NovoRoteadorICL cria uma instância do roteador orientado por In-Context Learning.
func NovoRoteadorICL(opts OpcoesICL) *RoteadorICL {
	if strings.TrimSpace(opts.URLRoteador) == "" {
		opts.URLRoteador = "http://127.0.0.1:8080/completion"
	}
	if opts.TokensMaxSaida <= 0 {
		opts.TokensMaxSaida = 96
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &RoteadorICL{opts: opts}
}

// ConstruirPromptICL monta o meta-prompt de roteamento com instruções de sistema,
// demonstrações few-shot contextualizadas e a consulta alvo.
func ConstruirPromptICL(exemplos []ExemploICL, prompt string, contextoTokens int) string {
	var sb strings.Builder
	sb.WriteString("Você é um componente roteador inteligente para um sistema de IA agêntica híbrida.\n")
	sb.WriteString("Sua tarefa é analisar a solicitação e escolher entre dois níveis de modelo:\n")
	sb.WriteString("- \"local\": modelo local leve em CPU (custo zero, ideal para interpretação de instruções simples, formatação, extração direta e contexto enxuto).\n")
	sb.WriteString("- \"nuvem\": modelo em nuvem de alta capacidade (ideal para planejamento em múltiplas etapas, raciocínio complexo, arquitetura, depuração profunda e uso/orquestração de ferramentas).\n\n")
	sb.WriteString("Responda APENAS com um objeto JSON válido no formato:\n")
	sb.WriteString("{\"destino\": \"local\" ou \"nuvem\", \"confianca\": 0.0 a 1.0, \"motivo\": \"justificativa concisa\"}\n\n")
	sb.WriteString("=== EXEMPLOS DE ROTEAMENTO (IN-CONTEXT LEARNING) ===\n")

	for i, ex := range exemplos {
		sb.WriteString(fmt.Sprintf("Exemplo %d [categoria=%s, contexto_tokens=%d]:\n", i+1, ex.Categoria, ex.ContextoTokens))
		sb.WriteString(fmt.Sprintf("Solicitação: %s\n", ex.Tarefa))
		sb.WriteString(fmt.Sprintf("Resposta: {\"destino\": %q, \"confianca\": %.2f, \"motivo\": %q}\n\n",
			ex.Destino, ex.Confianca, ex.Motivo))
	}

	sb.WriteString("=== NOVA SOLICITAÇÃO PARA AVALIAR ===\n")
	sb.WriteString(fmt.Sprintf("Contexto estimado: %d tokens\n", contextoTokens))
	sb.WriteString(fmt.Sprintf("Solicitação: %s\n", strings.TrimSpace(prompt)))
	sb.WriteString("Resposta: ")

	return sb.String()
}

// ExtrairJSONDecisao localiza e decodifica o primeiro objeto JSON contido na resposta textual do LLM.
func ExtrairJSONDecisao(texto string) (DecisaoRoteamento, error) {
	inicio := strings.IndexByte(texto, '{')
	fim := strings.LastIndexByte(texto, '}')
	if inicio == -1 || fim == -1 || fim <= inicio {
		return DecisaoRoteamento{}, fmt.Errorf("nenhum objeto JSON encontrado na resposta do roteador ICL: %q", texto)
	}

	trechoJSON := texto[inicio : fim+1]
	var decisao DecisaoRoteamento
	if err := json.Unmarshal([]byte(trechoJSON), &decisao); err != nil {
		return DecisaoRoteamento{}, fmt.Errorf("falha ao decodificar JSON do roteador ICL (%w): %q", err, trechoJSON)
	}

	if err := decisao.Validar(); err != nil {
		return DecisaoRoteamento{}, err
	}

	return decisao, nil
}

// estruturas internas para decodificar respostas tanto do llama-server (/completion) quanto OpenAI (/v1/chat/completions)
type respostaRoteadorCompletion struct {
	Content string `json:"content"`
	Timings *struct {
		PromptN    int `json:"prompt_n"`
		PredictedN int `json:"predicted_n"`
	} `json:"timings"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Text string `json:"text"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// Decidir executa o roteamento orientado por In-Context Learning consultando o modelo roteador,
// contabilizando latência e tokens gastos pelo próprio processo de decisão.
func (r *RoteadorICL) Decidir(ctx context.Context, prompt string, contextoTokens int) (DecisaoRoteamento, error) {
	if err := ctx.Err(); err != nil {
		return DecisaoRoteamento{}, err
	}

	if contextoTokens <= 0 {
		contextoTokens = len(prompt) / 4
		if contextoTokens < 50 {
			contextoTokens = 50
		}
	}

	exemplos := r.opts.Exemplos
	if len(exemplos) == 0 {
		carregados, err := CarregarExemplosICL()
		if err != nil {
			exemplos = ExemplosICLPadrao()
		} else {
			exemplos = carregados
		}
	}

	metaPrompt := ConstruirPromptICL(exemplos, prompt, contextoTokens)

	url := strings.TrimSpace(r.opts.URLRoteador)
	usaChatAPI := strings.Contains(url, "/chat/completions")

	var payload map[string]interface{}
	if usaChatAPI {
		modelo := r.opts.ModeloRoteador
		if modelo == "" {
			modelo = "local-router"
		}
		payload = map[string]interface{}{
			"model": modelo,
			"messages": []map[string]string{
				{"role": "user", "content": metaPrompt},
			},
			"temperature": 0.0,
			"max_tokens":  r.opts.TokensMaxSaida,
		}
	} else {
		// Se o chamador passou apenas a URL base (ex: http://127.0.0.1:8080), acrescenta /completion
		if !strings.HasSuffix(url, "/completion") {
			url = strings.TrimRight(url, "/") + "/completion"
		}
		payload = map[string]interface{}{
			"prompt":      metaPrompt,
			"n_predict":   r.opts.TokensMaxSaida,
			"temperature": 0.0,
			"stop":        []string{"\n\n", "=== "},
		}
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return DecisaoRoteamento{}, fmt.Errorf("falha ao serializar requisição do roteador ICL: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return DecisaoRoteamento{}, fmt.Errorf("falha ao criar requisição HTTP do roteador ICL: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey := os.Getenv("GROQ_API_KEY"); apiKey != "" && strings.Contains(url, "groq.com") {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	inicio := time.Now()
	resp, err := r.opts.HTTPClient.Do(req)
	latenciaMS := time.Since(inicio).Milliseconds()
	if err != nil {
		if r.opts.FallbackRouter != nil {
			decFallback, errFb := r.opts.FallbackRouter.Decidir(ctx, prompt, contextoTokens)
			if errFb == nil {
				decFallback.Motivo = fmt.Sprintf("[fallback ICL->heurístico: %v] %s", err, decFallback.Motivo)
				decFallback.LatenciaMS += latenciaMS
				return decFallback, nil
			}
		}
		return DecisaoRoteamento{}, fmt.Errorf("erro de comunicação com o modelo roteador ICL em %s: %w", url, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return DecisaoRoteamento{}, fmt.Errorf("falha ao ler resposta do roteador ICL: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return DecisaoRoteamento{}, fmt.Errorf("roteador ICL retornou status HTTP %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed respostaRoteadorCompletion
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return DecisaoRoteamento{}, fmt.Errorf("resposta JSON inválida do servidor no roteador ICL: %w", err)
	}

	conteudo := parsed.Content
	if conteudo == "" && len(parsed.Choices) > 0 {
		if parsed.Choices[0].Message.Content != "" {
			conteudo = parsed.Choices[0].Message.Content
		} else {
			conteudo = parsed.Choices[0].Text
		}
	}

	tokensGasto := 0
	if parsed.Timings != nil && (parsed.Timings.PromptN > 0 || parsed.Timings.PredictedN > 0) {
		tokensGasto = parsed.Timings.PromptN + parsed.Timings.PredictedN
	} else if parsed.Usage != nil && parsed.Usage.TotalTokens > 0 {
		tokensGasto = parsed.Usage.TotalTokens
	} else {
		// Estimativa conservadora caso o servidor não retorne contagem de tokens
		tokensGasto = (len(metaPrompt) + len(conteudo)) / 4
	}

	decisao, err := ExtrairJSONDecisao(conteudo)
	if err != nil {
		if r.opts.FallbackRouter != nil {
			decFallback, errFb := r.opts.FallbackRouter.Decidir(ctx, prompt, contextoTokens)
			if errFb == nil {
				decFallback.Motivo = fmt.Sprintf("[fallback ICL JSON inválido] %s", decFallback.Motivo)
				decFallback.LatenciaMS += latenciaMS
				decFallback.TokensGasto = tokensGasto
				return decFallback, nil
			}
		}
		return DecisaoRoteamento{}, err
	}

	decisao.LatenciaMS = latenciaMS
	decisao.TokensGasto = tokensGasto
	return decisao, nil
}
