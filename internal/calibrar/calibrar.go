package calibrar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"ssdai/internal/perfil"
)

// Constantes com padrões caso não informados por flag ou ambiente
const (
	PadraoURLLocal    = "http://127.0.0.1:8080"
	PadraoURLGroq     = "https://api.groq.com/openai/v1/chat/completions"
	PadraoModeloLocal = "local-default"
	PadraoModeloGroq  = "llama-3.1-8b-instant"
)

// OpcoesCalibracao contém os parâmetros de execução da calibração.
type OpcoesCalibracao struct {
	URLLocal      string
	URLGroq       string
	ModeloLocal   string
	ModeloGroq    string
	TamanhoPrompt int
	Tamanhos      []int // Lista de tamanhos para calibração multi-ponto (ex: 1000, 4000, 8000)
	TokensSaida   int
	Debug         bool
	HTTPClient    *http.Client
}

// RespostaLlamaTimings reflete a estrutura de timings retornada pelo llama-server (/completion).
type RespostaLlamaTimings struct {
	PromptN            int     `json:"prompt_n"`
	PromptMs           float64 `json:"prompt_ms"`
	PromptPerSecond    float64 `json:"prompt_per_second"`
	PredictedN         int     `json:"predicted_n"`
	PredictedMs        float64 `json:"predicted_ms"`
	PredictedPerSecond float64 `json:"predicted_per_second"`
}

// RespostaLlamaCompletion mapeia a resposta do endpoint /completion do llama.cpp.
type RespostaLlamaCompletion struct {
	Content string                `json:"content"`
	Timings *RespostaLlamaTimings `json:"timings"`
}

// RespostaGroqUsage reflete a contagem de tokens e eventuais tempos internos da Groq.
type RespostaGroqUsage struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	PromptTime       float64 `json:"prompt_time"`     // Segundos (pode ser omitido)
	CompletionTime   float64 `json:"completion_time"` // Segundos (pode ser omitido)
	TotalTime        float64 `json:"total_time"`      // Segundos (pode ser omitido)
}

// RespostaGroqChat mapeia a resposta de chat completions compatível com OpenAI.
type RespostaGroqChat struct {
	ID    string            `json:"id"`
	Usage RespostaGroqUsage `json:"usage"`
}

// InfoRateLimit contém os cabeçalhos de rate limit retornados pela Groq.
type InfoRateLimit struct {
	LimitRequests     string
	LimitTokens       string
	RemainingRequests string
	RemainingTokens   string
	ResetRequests     string
	ResetTokens       string
}

// ResultadoCalibracao guarda as velocidades medidas em tokens por segundo e eventuais cabeçalhos de rate limit.
type ResultadoCalibracao struct {
	PromptTokensSec float64
	GenTokensSec    float64
	RateLimit       *InfoRateLimit
}

// GerarPrompt gera um texto de teste sintético aproximado para o número de tokens solicitado.
// Usamos repetição de palavras controladas para compor um contexto estável.
func GerarPrompt(tamanhoTokens int) string {
	if tamanhoTokens <= 0 {
		tamanhoTokens = 50
	}

	// Usamos termos curtos de código (1 palavra ≈ 1 token em modelos de código BPE)
	palavrasBase := []string{
		"func", "type", "var", "int", "err",
		"nil", "for", "map", "len", "ret",
	}

	var sb strings.Builder
	sb.WriteString("Instrução: analise o código a seguir e gere um resumo técnico.\n")

	// Aproximação: 1 palavra ~ 1 token
	adicionados := 10
	for adicionados < tamanhoTokens {
		idx := (adicionados) % len(palavrasBase)
		sb.WriteString(palavrasBase[idx])
		sb.WriteString(" ")
		adicionados++
	}

	return sb.String()
}

// ObterClientHTTP retorna o cliente configurado ou um padrão com timeout razoável.
func ObterClientHTTP(opts *OpcoesCalibracao) *http.Client {
	if opts != nil && opts.HTTPClient != nil {
		return opts.HTTPClient
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// CalibrarLocal testa e mede a velocidade do llama-server.
func CalibrarLocal(ctx context.Context, opts OpcoesCalibracao) (*ResultadoCalibracao, error) {
	urlBase := strings.TrimRight(opts.URLLocal, "/")
	if urlBase == "" {
		urlBase = PadraoURLLocal
	}

	client := ObterClientHTTP(&opts)

	// 1. Health check prévio para fornecer diagnóstico amigável se estiver fora do ar
	healthURL := urlBase + "/health"
	reqHealth, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return nil, fmt.Errorf("falha ao criar requisição de health check para llama-server: %w", err)
	}

	respHealth, err := client.Do(reqHealth)
	if err != nil {
		return nil, fmt.Errorf("llama-server fora do ar em %s. Verifique se o servidor local está em execução com 'bin\\llama-server.exe -m models\\... -c ...': %w", urlBase, err)
	}
	_ = respHealth.Body.Close()

	if respHealth.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("llama-server em %s respondeu com status inesperado %d no health check", urlBase, respHealth.StatusCode)
	}

	// 2. Medição com requisição ao endpoint /completion
	completionURL := urlBase + "/completion"
	prompt := GerarPrompt(opts.TamanhoPrompt)
	nPredict := opts.TokensSaida
	if nPredict <= 0 {
		nPredict = 64
	}

	payload := map[string]interface{}{
		"prompt":       prompt,
		"n_predict":    nPredict,
		"temperature":  0.0,
		"cache_prompt": false,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("falha ao codificar payload para llama-server: %w", err)
	}

	reqCompletion, err := http.NewRequestWithContext(ctx, http.MethodPost, completionURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("falha ao criar requisição para %s: %w", completionURL, err)
	}
	reqCompletion.Header.Set("Content-Type", "application/json")

	inicio := time.Now()
	resp, err := client.Do(reqCompletion)
	duracaoWallClock := time.Since(inicio)
	if err != nil {
		return nil, fmt.Errorf("falha na requisição de calibração para llama-server (%s): %w", completionURL, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("falha ao ler resposta do llama-server: %w", err)
	}

	if opts.Debug {
		fmt.Printf("\n[DEBUG] [llama-server] POST %s\nStatus: %s\nCorpo da Resposta:\n%s\n\n", completionURL, resp.Status, string(respBytes))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("llama-server retornou status de erro %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed RespostaLlamaCompletion
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("resposta inválida do llama-server (%w). Resposta: %s", err, string(respBytes))
	}

	res := &ResultadoCalibracao{}
	if parsed.Timings != nil && parsed.Timings.PromptPerSecond > 0 && parsed.Timings.PredictedPerSecond > 0 {
		res.PromptTokensSec = parsed.Timings.PromptPerSecond
		res.GenTokensSec = parsed.Timings.PredictedPerSecond
	} else {
		// Fallback por tempo de relógio caso o llama-server não retorne timings detalhados
		totalTokens := float64(opts.TamanhoPrompt + nPredict)
		segundos := duracaoWallClock.Seconds()
		if segundos <= 0 {
			segundos = 0.01
		}
		tokSec := totalTokens / segundos
		res.PromptTokensSec = tokSec
		res.GenTokensSec = tokSec
	}

	return res, nil
}

// CalibrarGroq testa e mede a velocidade da API Groq.
func CalibrarGroq(ctx context.Context, opts OpcoesCalibracao) (*ResultadoCalibracao, error) {
	apiKey := os.Getenv("GROQ_API_KEY")
	if apiKey == "" {
		return nil, errors.New("chave da API do Groq ausente: defina a variável de ambiente GROQ_API_KEY (ex: set GROQ_API_KEY=gsk_...)")
	}

	url := opts.URLGroq
	if url == "" {
		url = PadraoURLGroq
	}

	modelo := opts.ModeloGroq
	if modelo == "" {
		modelo = PadraoModeloGroq
	}

	maxTokens := opts.TokensSaida
	if maxTokens <= 0 {
		maxTokens = 64
	}

	prompt := GerarPrompt(opts.TamanhoPrompt)
	payload := map[string]interface{}{
		"model": modelo,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
		"max_tokens": maxTokens,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("falha ao codificar payload para Groq: %w", err)
	}

	client := ObterClientHTTP(&opts)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("falha ao montar requisição para Groq: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	// Importante: A chave é enviada no cabeçalho conforme especificação
	req.Header.Set("Authorization", "Bearer "+apiKey)

	inicio := time.Now()
	resp, err := client.Do(req)
	duracaoWallClock := time.Since(inicio)
	if err != nil {
		return nil, fmt.Errorf("falha na conexão com a API Groq (%s): %w", url, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("falha ao ler resposta da Groq: %w", err)
	}

	if opts.Debug {
		// NUNCA exibe a chave da API no debug, apenas headers seguros e resposta
		fmt.Printf("\n[DEBUG] [Groq] POST %s\nStatus: %s\nCorpo da Resposta:\n%s\n\n", url, resp.Status, string(respBytes))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API Groq retornou status %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed RespostaGroqChat
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("formato de resposta da Groq inválido: %w", err)
	}

	res := &ResultadoCalibracao{}

	// Lê cabeçalhos de Rate Limit descritos na documentação docs/groq.md
	rl := &InfoRateLimit{
		LimitRequests:     resp.Header.Get("x-ratelimit-limit-requests"),
		LimitTokens:       resp.Header.Get("x-ratelimit-limit-tokens"),
		RemainingRequests: resp.Header.Get("x-ratelimit-remaining-requests"),
		RemainingTokens:   resp.Header.Get("x-ratelimit-remaining-tokens"),
		ResetRequests:     resp.Header.Get("x-ratelimit-reset-requests"),
		ResetTokens:       resp.Header.Get("x-ratelimit-reset-tokens"),
	}
	if rl.RemainingRequests != "" || rl.RemainingTokens != "" {
		res.RateLimit = rl
	}

	u := parsed.Usage

	// Caso os tempos internos estejam presentes
	if u.PromptTime > 0 && u.CompletionTime > 0 {
		res.PromptTokensSec = float64(u.PromptTokens) / u.PromptTime
		res.GenTokensSec = float64(u.CompletionTokens) / u.CompletionTime
	} else if u.TotalTime > 0 && u.TotalTokens > 0 {
		// Se apenas o total_time veio preenchido
		taxa := float64(u.TotalTokens) / u.TotalTime
		res.PromptTokensSec = taxa
		res.GenTokensSec = taxa
	} else {
		// Caso a resposta NÃO traga tempos internos de processamento:
		// Recorremos à medição do tempo total de relógio (wall-clock) da requisição
		segundos := duracaoWallClock.Seconds()
		if segundos <= 0 {
			segundos = 0.001
		}
		totalTok := float64(u.TotalTokens)
		if totalTok <= 0 {
			totalTok = float64(opts.TamanhoPrompt + maxTokens)
		}
		taxa := totalTok / segundos
		res.PromptTokensSec = taxa
		res.GenTokensSec = taxa
	}

	return res, nil
}

// ExecutarCalibracao coordena a calibração de ambos os provedores e salva o perfil.
// Se opts.Tamanhos contiver múltiplos tamanhos (ou pelo menos um), calibra para cada contexto
// registrando a lista de pontos para interpolação na Fase 2.
func ExecutarCalibracao(ctx context.Context, opts OpcoesCalibracao) (*perfil.Perfil, error) {
	modeloLocal := opts.ModeloLocal
	if modeloLocal == "" {
		modeloLocal = PadraoModeloLocal
	}
	modeloGroq := opts.ModeloGroq
	if modeloGroq == "" {
		modeloGroq = PadraoModeloGroq
	}

	p := perfil.NovoPerfil(modeloLocal, modeloGroq)

	tamanhos := opts.Tamanhos
	if len(tamanhos) == 0 {
		if opts.TamanhoPrompt > 0 {
			tamanhos = []int{opts.TamanhoPrompt}
		} else {
			tamanhos = []int{200}
		}
	}

	// Carrega perfil anterior caso exista para preservar métricas Groq se GROQ_API_KEY estiver ausente
	perfilAntigo, _ := perfil.Carregar()
	groqPromptRef := 480.0
	groqGenRef := 280.0
	if perfilAntigo != nil && perfilAntigo.GroqPromptTokensSec > 0 && perfilAntigo.GroqGenTokensSec > 0 {
		groqPromptRef = perfilAntigo.GroqPromptTokensSec
		groqGenRef = perfilAntigo.GroqGenTokensSec
	}

	for _, tam := range tamanhos {
		optsAtual := opts
		optsAtual.TamanhoPrompt = tam

		fmt.Printf("\n--- Calibrando contexto de %d tokens ---\n", tam)

		// 1. Calibrar llama-server
		fmt.Printf("Calibrando modelo local (%s) para %d tokens...\n", modeloLocal, tam)
		resLocal, err := CalibrarLocal(ctx, optsAtual)
		if err != nil {
			return nil, fmt.Errorf("erro na calibração local (contexto %d): %w", tam, err)
		}
		fmt.Printf("-> Local: Prompt=%.1f tok/s | Geração=%.1f tok/s\n", resLocal.PromptTokensSec, resLocal.GenTokensSec)

		// 2. Calibrar Groq (ou usar referência se sem chave/offline)
		var resGroq *ResultadoCalibracao
		if strings.TrimSpace(os.Getenv("GROQ_API_KEY")) == "" {
			fmt.Printf("Aviso: GROQ_API_KEY ausente. Mantendo referência Groq (Prompt=%.1f tok/s | Geração=%.1f tok/s)\n", groqPromptRef, groqGenRef)
			resGroq = &ResultadoCalibracao{
				PromptTokensSec: groqPromptRef,
				GenTokensSec:    groqGenRef,
			}
		} else {
			fmt.Printf("Calibrando Groq (%s) para %d tokens...\n", modeloGroq, tam)
			resGroq, err = CalibrarGroq(ctx, optsAtual)
			if err != nil {
				return nil, fmt.Errorf("erro na calibração Groq (contexto %d): %w", tam, err)
			}
			fmt.Printf("-> Groq: Prompt=%.1f tok/s | Geração=%.1f tok/s\n", resGroq.PromptTokensSec, resGroq.GenTokensSec)
			if resGroq.RateLimit != nil {
				fmt.Printf("   Rate Limit Groq restante: %s reqs | %s tokens (reset: %s)\n",
					resGroq.RateLimit.RemainingRequests, resGroq.RateLimit.RemainingTokens, resGroq.RateLimit.ResetTokens)
			}
		}

		ponto := perfil.PontoCalibracao{
			TamanhoContexto:      tam,
			LocalPromptTokensSec: resLocal.PromptTokensSec,
			LocalGenTokensSec:    resLocal.GenTokensSec,
			GroqPromptTokensSec:  resGroq.PromptTokensSec,
			GroqGenTokensSec:     resGroq.GenTokensSec,
		}
		p.Pontos = append(p.Pontos, ponto)

		// Mantém o primeiro ou último ponto também nos campos legados para retrocompatibilidade
		if len(p.Pontos) == 1 {
			p.LocalPromptTokensSec = resLocal.PromptTokensSec
			p.LocalGenTokensSec = resLocal.GenTokensSec
			p.GroqPromptTokensSec = resGroq.PromptTokensSec
			p.GroqGenTokensSec = resGroq.GenTokensSec
		}
	}

	// Salva atomicamente no perfil.json
	if err := perfil.Salvar(p); err != nil {
		return nil, fmt.Errorf("falha ao salvar perfil calibrado: %w", err)
	}

	return p, nil
}
