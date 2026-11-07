package benchmark

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ssdai/internal/estimar"
	"ssdai/internal/perfil"
	"ssdai/internal/proxy"
	"ssdai/internal/router"
)

// Preços de referência por 1 milhão de tokens na nuvem (USD) para estimativa de custo experimental.
// O modo local (CPU) possui custo marginal de API igual a $0.00.
const (
	PrecoNuvemPromptPorMilhaoUSD = 0.59 // ex: Llama 3.3 70B na Groq ($0.59 / 1M input tokens)
	PrecoNuvemSaidaPorMilhaoUSD  = 0.79 // ex: Llama 3.3 70B na Groq ($0.79 / 1M output tokens)
)

// AssercaoTarefa define critérios objetivos de verificação de qualidade da resposta gerada.
type AssercaoTarefa struct {
	// TermosObrigatorios (case-insensitive) que devem estar presentes na resposta
	TermosObrigatorios []string `json:"termos_obrigatorios,omitempty"`
	// TermosProibidos que não podem aparecer na resposta
	TermosProibidos []string `json:"termos_proibidos,omitempty"`
	// ExigirJSONValido verifica se a resposta contém um objeto ou array JSON sintaticamente válido
	ExigirJSONValido bool `json:"exigir_json_valido,omitempty"`
	// TamanhoMinimoCaracteres exige um comprimento mínimo de resposta
	TamanhoMinimoCaracteres int `json:"tamanho_minimo_caracteres,omitempty"`
}

// TarefaBenchmark representa um item padronizado do dataset experimental.
type TarefaBenchmark struct {
	ID             string         `json:"id_tarefa"`
	Tipo           string         `json:"tipo"` // ex: "bugfix", "refactor", "interpretacao", "extracao_transformacao", "planejamento", "uso_ferramentas"
	Prompt         string         `json:"prompt"`
	ContextoTokens int            `json:"contexto_tokens"`
	MaxTokensSaida int            `json:"max_tokens_saida,omitempty"`
	Assercoes      AssercaoTarefa `json:"assercoes"`
}

// ResultadoBenchmark representa uma linha gravada no arquivo de saída (.jsonl) do experimento.
type ResultadoBenchmark struct {
	IDTarefa           string  `json:"id_tarefa"`
	Tipo               string  `json:"tipo"`
	Condicao           string  `json:"condicao"`
	DestinoEscolhido   string  `json:"destino_escolhido"`
	ModeloEscolhido    string  `json:"modelo_escolhido"`
	LatenciaRoteadorMS int64   `json:"latencia_roteador_ms"`
	LatenciaTotalMS    int64   `json:"latencia_total_ms"`
	TokensRoteador     int     `json:"tokens_roteador"`
	TokensPrompt       int     `json:"tokens_prompt"`
	TokensGerados      int     `json:"tokens_gerados"`
	CustoEstimadoUSD   float64 `json:"custo_estimado_usd"`
	EstouroRateLimit   bool    `json:"estouro_rate_limit"`
	SucessoAssercoes   bool    `json:"sucesso_assercoes"`
	ScoreQualidade     float64 `json:"score_qualidade"`
	Erro               string  `json:"erro,omitempty"`
}

// ResumoCondicao consolida as métricas estatísticas agregadas de uma condição experimental.
type ResumoCondicao struct {
	Condicao              string
	TotalTarefas          int
	TarefasComSucesso     int
	TaxaSucessoAssercoes  float64
	ScoreQualidadeMedio   float64
	LatenciaRoteadorMedia float64
	LatenciaTotalMedia    float64
	TotalTokensPrompt     int
	TotalTokensGerados    int
	CustoTotalUSD         float64
	EncaminhadasLocal     int
	EncaminhadasNuvem     int
	EstourosRateLimit     int
}

// OpcoesBenchmark configura a execução de uma bateria de experimentos.
type OpcoesBenchmark struct {
	CaminhoDataset string
	Condicao       string // "1", "2", "3", "4" ou "all"
	CaminhoSaida   string
	URLLocal       string // Endpoint local (padrão: http://127.0.0.1:8080/completion)
	URLNuvem       string // Endpoint nuvem (padrão: https://api.groq.com/openai/v1/chat/completions)
	URLRoteadorICL string // Endpoint para decisão ICL (padrão: http://127.0.0.1:8080/completion)
	Perfil         *perfil.Perfil
	HTTPClient     *http.Client
	OutWriter      io.Writer
}

// DatasetPadrao fornece uma suíte reproduzível de tarefas agênticas cobrindo bugfix, refactor
// e as categorias metodológicas do Mestrado.
func DatasetPadrao() []TarefaBenchmark {
	return []TarefaBenchmark{
		{
			ID:             "t01_extracao_json",
			Tipo:           "extracao_transformacao",
			Prompt:         "Extraia os dados do cliente 'João Silva, email joao@empresa.com.br, plano PRO' e retorne exclusivamente um JSON contendo as chaves nome, email e plano.",
			ContextoTokens: 220,
			MaxTokensSaida: 80,
			Assercoes: AssercaoTarefa{
				TermosObrigatorios:      []string{"nome", "email", "plano"},
				ExigirJSONValido:        true,
				TamanhoMinimoCaracteres: 20,
			},
		},
		{
			ID:             "t02_bugfix_nil_pointer",
			Tipo:           "bugfix",
			Prompt:         "Corrija o bug de nil pointer dereference na função Go: func ObterNome(u *Usuario) string { return u.Nome }. Explique a verificação if u == nil.",
			ContextoTokens: 320,
			MaxTokensSaida: 120,
			Assercoes: AssercaoTarefa{
				TermosObrigatorios:      []string{"nil", "return"},
				TamanhoMinimoCaracteres: 25,
			},
		},
		{
			ID:             "t03_refactor_planejamento",
			Tipo:           "refactor",
			Prompt:         "Elabore um planejamento passo a passo em etapas para refatorar um monolito em arquitetura modular Go usando interfaces, uso de ferramenta de lint e testes unitários.",
			ContextoTokens: 1650,
			MaxTokensSaida: 180,
			Assercoes: AssercaoTarefa{
				TermosObrigatorios:      []string{"interface", "teste"},
				TamanhoMinimoCaracteres: 40,
			},
		},
		{
			ID:             "t04_uso_ferramentas_agente",
			Tipo:           "uso_ferramentas",
			Prompt:         "Você é um agente com acesso à ferramenta executar_consulta_sql(query). Planeje em etapas a investigação de lentidão na tabela pedidos e gere um JSON com a chamada da ferramenta.",
			ContextoTokens: 1800,
			MaxTokensSaida: 160,
			Assercoes: AssercaoTarefa{
				TermosObrigatorios:      []string{"pedidos"},
				TamanhoMinimoCaracteres: 30,
			},
		},
	}
}

// CarregarDataset lê o arquivo JSON de tarefas ou retorna o DatasetPadrao se o caminho for vazio
// ou não existir ainda no disco.
func CarregarDataset(caminho string) ([]TarefaBenchmark, error) {
	if strings.TrimSpace(caminho) == "" {
		caminhoPadrao := filepath.Join(perfil.Raiz(), "config", "dataset_benchmark.json")
		if _, err := os.Stat(caminhoPadrao); err == nil {
			caminho = caminhoPadrao
		} else {
			return DatasetPadrao(), nil
		}
	}

	dados, err := os.ReadFile(caminho)
	if err != nil {
		return nil, fmt.Errorf("falha ao ler dataset de benchmark em %s: %w", caminho, err)
	}

	var tarefas []TarefaBenchmark
	if err := json.Unmarshal(dados, &tarefas); err != nil {
		return nil, fmt.Errorf("JSON inválido no dataset %s: %w", caminho, err)
	}
	if len(tarefas) == 0 {
		return nil, fmt.Errorf("dataset em %s não contém nenhuma tarefa", caminho)
	}

	return tarefas, nil
}

// AvaliarAssercoes verifica os critérios esperados sobre o texto gerado pelo modelo,
// retornando se todas as asserções passaram e um score contínuo entre 0.0 e 1.0.
func AvaliarAssercoes(resposta string, a AssercaoTarefa) (bool, float64) {
	totalChecks := 0
	checksPassados := 0
	lowerResp := strings.ToLower(resposta)

	if a.TamanhoMinimoCaracteres > 0 {
		totalChecks++
		if len(strings.TrimSpace(resposta)) >= a.TamanhoMinimoCaracteres {
			checksPassados++
		}
	}

	for _, termo := range a.TermosObrigatorios {
		totalChecks++
		if strings.Contains(lowerResp, strings.ToLower(termo)) {
			checksPassados++
		}
	}

	for _, proibido := range a.TermosProibidos {
		totalChecks++
		if !strings.Contains(lowerResp, strings.ToLower(proibido)) {
			checksPassados++
		}
	}

	if a.ExigirJSONValido {
		totalChecks++
		iniObj := strings.IndexByte(resposta, '{')
		fimObj := strings.LastIndexByte(resposta, '}')
		if iniObj != -1 && fimObj > iniObj {
			var js map[string]interface{}
			if json.Unmarshal([]byte(resposta[iniObj:fimObj+1]), &js) == nil {
				checksPassados++
			}
		}
	}

	if totalChecks == 0 {
		if len(strings.TrimSpace(resposta)) > 0 {
			return true, 1.0
		}
		return false, 0.0
	}

	score := float64(checksPassados) / float64(totalChecks)
	score = math.Round(score*100) / 100
	return checksPassados == totalChecks, score
}

// CalcularCustoUSD estima o custo financeiro da chamada (0.0 para inferência local em CPU;
// tarifação por token para chamadas enviadas à nuvem).
func CalcularCustoUSD(destino string, tokensPrompt, tokensGerados int) float64 {
	if destino == router.DestinoLocal {
		return 0.0
	}
	custoPrompt := (float64(tokensPrompt) / 1_000_000.0) * PrecoNuvemPromptPorMilhaoUSD
	custoSaida := (float64(tokensGerados) / 1_000_000.0) * PrecoNuvemSaidaPorMilhaoUSD
	total := custoPrompt + custoSaida
	return math.Round(total*1e7) / 1e7
}

// SalvarResultadosJSONL grava atomicamente a lista de resultados em formato JSON Lines (.jsonl).
func SalvarResultadosJSONL(caminho string, resultados []ResultadoBenchmark) error {
	if strings.TrimSpace(caminho) == "" {
		caminho = filepath.Join(perfil.Raiz(), "config", "resultados_benchmark.jsonl")
	}

	dir := filepath.Dir(caminho)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("falha ao criar diretório para resultados %s: %w", dir, err)
	}

	var linhasExistentes []byte
	if dadosAntigos, err := os.ReadFile(caminho); err == nil && len(dadosAntigos) > 0 {
		linhasExistentes = dadosAntigos
		if linhasExistentes[len(linhasExistentes)-1] != '\n' {
			linhasExistentes = append(linhasExistentes, '\n')
		}
	}

	tmpFile, err := os.CreateTemp(dir, "bench-res-*.tmp")
	if err != nil {
		return fmt.Errorf("falha ao criar arquivo temporário de benchmark: %w", err)
	}
	tmpName := tmpFile.Name()

	sucesso := false
	defer func() {
		if !sucesso {
			_ = os.Remove(tmpName)
		}
	}()

	if len(linhasExistentes) > 0 {
		if _, err := tmpFile.Write(linhasExistentes); err != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("falha ao copiar resultados anteriores: %w", err)
		}
	}

	for _, r := range resultados {
		linha, errM := json.Marshal(r)
		if errM != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("falha ao serializar resultado da tarefa %s: %w", r.IDTarefa, errM)
		}
		linha = append(linha, '\n')
		if _, errW := tmpFile.Write(linha); errW != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("falha ao gravar linha de resultado: %w", errW)
		}
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao sincronizar resultados em disco: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("falha ao fechar arquivo temporário de resultados: %w", err)
	}
	if err := os.Rename(tmpName, caminho); err != nil {
		return fmt.Errorf("falha ao renomear arquivo temporário para %s: %w", caminho, err)
	}

	sucesso = true
	return nil
}

// ExecutarBenchmark roda a suíte de tarefas nas condições selecionadas ("1", "2", "3", "4" ou "all"),
// grava os resultados no arquivo .jsonl e retorna a lista detalhada de execuções.
func ExecutarBenchmark(ctx context.Context, opts OpcoesBenchmark) ([]ResultadoBenchmark, error) {
	if opts.OutWriter == nil {
		opts.OutWriter = os.Stdout
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 120 * time.Second}
	}
	if strings.TrimSpace(opts.URLLocal) == "" {
		opts.URLLocal = "http://127.0.0.1:8080/completion"
	}
	if strings.TrimSpace(opts.URLNuvem) == "" {
		opts.URLNuvem = "https://api.groq.com/openai/v1/chat/completions"
	}
	if strings.TrimSpace(opts.URLRoteadorICL) == "" {
		opts.URLRoteadorICL = opts.URLLocal
	}

	p := opts.Perfil
	if p == nil {
		carregado, err := perfil.Carregar()
		if err != nil {
			return nil, fmt.Errorf("benchmark requer perfil calibrado: %w", err)
		}
		p = carregado
	}

	tarefas, err := CarregarDataset(opts.CaminhoDataset)
	if err != nil {
		return nil, err
	}

	var condicoes []string
	condArg := strings.ToLower(strings.TrimSpace(opts.Condicao))
	if condArg == "" || condArg == "all" || condArg == "todas" {
		condicoes = []string{"1", "2", "3", "4"}
	} else {
		partes := strings.Split(condArg, ",")
		for _, pt := range partes {
			id, _, errN := proxy.NormalizarCondicao(pt)
			if errN != nil {
				return nil, errN
			}
			condicoes = append(condicoes, id)
		}
	}

	var todosResultados []ResultadoBenchmark

	for _, condID := range condicoes {
		_, politica, _ := proxy.NormalizarCondicao(condID)
		heurFallback := router.NovoRoteadorHeuristico(router.OpcoesHeuristicas{Perfil: p})
		rot, errR := router.NovoRouter(politica, router.ConfigRouter{
			Heuristica: router.OpcoesHeuristicas{Perfil: p},
			ICL: router.OpcoesICL{
				URLRoteador:    opts.URLRoteadorICL,
				HTTPClient:     opts.HTTPClient,
				FallbackRouter: heurFallback,
			},
		})
		if errR != nil {
			return nil, errR
		}

		fmt.Fprintf(opts.OutWriter, "\n=== Executando Condição Experimental %s (%s) — %d tarefas ===\n",
			condID, strings.ToUpper(politica), len(tarefas))

		for _, t := range tarefas {
			res := executarTarefaUnica(ctx, opts, p, condID, rot, t)
			todosResultados = append(todosResultados, res)

			statusStr := "OK"
			if res.Erro != "" {
				statusStr = "ERRO: " + res.Erro
			} else if !res.SucessoAssercoes {
				statusStr = fmt.Sprintf("PARCIAL (score=%.2f)", res.ScoreQualidade)
			}

			fmt.Fprintf(opts.OutWriter,
				"  [%s] tipo=%-12s -> %-5s (%s) | rot=%3dms | total=%5dms | tok=%d+%d | $%.6f | %s\n",
				res.IDTarefa, res.Tipo, strings.ToUpper(res.DestinoEscolhido), res.ModeloEscolhido,
				res.LatenciaRoteadorMS, res.LatenciaTotalMS, res.TokensPrompt, res.TokensGerados,
				res.CustoEstimadoUSD, statusStr)
		}
	}

	if strings.TrimSpace(opts.CaminhoSaida) != "" {
		if err := SalvarResultadosJSONL(opts.CaminhoSaida, todosResultados); err != nil {
			return todosResultados, err
		}
	}

	ImprimirTabelaResumo(opts.OutWriter, todosResultados)
	return todosResultados, nil
}

func executarTarefaUnica(
	ctx context.Context,
	opts OpcoesBenchmark,
	p *perfil.Perfil,
	condID string,
	rot router.Router,
	t TarefaBenchmark,
) ResultadoBenchmark {
	inicioTotal := time.Now()
	maxOut := t.MaxTokensSaida
	if maxOut <= 0 {
		maxOut = 128
	}

	decisao, errDec := rot.Decidir(ctx, t.Prompt, t.ContextoTokens)
	if errDec != nil {
		return ResultadoBenchmark{
			IDTarefa:        t.ID,
			Tipo:            t.Tipo,
			Condicao:        condID,
			LatenciaTotalMS: time.Since(inicioTotal).Milliseconds(),
			Erro:            fmt.Sprintf("falha no roteador: %v", errDec),
		}
	}

	// Verifica se haveria estouro de rate limit analítico para registro experimental
	estouroRL := false
	if comp, errC := estimar.CompararComOpcoes(p, estimar.OpcoesEstimativa{
		PromptTokens: t.ContextoTokens,
		GenTokens:    maxOut,
		Rodadas:      1,
	}); errC == nil && comp.AvisoLimite != nil && decisao.Destino == router.DestinoNuvem {
		estouroRL = true
	}

	var modeloEscolhido, textoResposta string
	var tokPrompt, tokGerados int
	var estouroHTTP bool
	var errExec error

	if decisao.Destino == router.DestinoLocal {
		modeloEscolhido = p.ModeloLocal
		textoResposta, tokPrompt, tokGerados, errExec = invocarLocal(ctx, opts.HTTPClient, opts.URLLocal, t.Prompt, t.ContextoTokens, maxOut)
	} else {
		modeloEscolhido = p.ModeloGroq
		textoResposta, tokPrompt, tokGerados, estouroHTTP, errExec = invocarNuvem(ctx, opts.HTTPClient, opts.URLNuvem, modeloEscolhido, t.Prompt, t.ContextoTokens, maxOut)
		if estouroHTTP {
			estouroRL = true
		}
	}

	latenciaTotalMS := time.Since(inicioTotal).Milliseconds()

	res := ResultadoBenchmark{
		IDTarefa:           t.ID,
		Tipo:               t.Tipo,
		Condicao:           condID,
		DestinoEscolhido:   decisao.Destino,
		ModeloEscolhido:    modeloEscolhido,
		LatenciaRoteadorMS: decisao.LatenciaMS,
		LatenciaTotalMS:    latenciaTotalMS,
		TokensRoteador:     decisao.TokensGasto,
		TokensPrompt:       tokPrompt,
		TokensGerados:      tokGerados,
		CustoEstimadoUSD:   CalcularCustoUSD(decisao.Destino, tokPrompt, tokGerados),
		EstouroRateLimit:   estouroRL,
	}

	if errExec != nil {
		res.Erro = errExec.Error()
		return res
	}

	passou, score := AvaliarAssercoes(textoResposta, t.Assercoes)
	res.SucessoAssercoes = passou
	res.ScoreQualidade = score
	return res
}

func invocarLocal(ctx context.Context, client *http.Client, url string, prompt string, tokensEst, maxOut int) (string, int, int, error) {
	if !strings.HasSuffix(url, "/completion") && !strings.Contains(url, "/chat/completions") {
		url = strings.TrimRight(url, "/") + "/completion"
	}

	payload := map[string]interface{}{
		"prompt":      prompt,
		"n_predict":   maxOut,
		"temperature": 0.0,
	}
	b, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return "", 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, 0, fmt.Errorf("erro ao chamar llama-server (%s): %w", url, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, 0, fmt.Errorf("llama-server retornou HTTP %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed struct {
		Content string `json:"content"`
		Timings *struct {
			PromptN    int `json:"prompt_n"`
			PredictedN int `json:"predicted_n"`
		} `json:"timings"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", 0, 0, err
	}

	pTok := tokensEst
	gTok := len(parsed.Content) / 4
	if parsed.Timings != nil {
		if parsed.Timings.PromptN > 0 {
			pTok = parsed.Timings.PromptN
		}
		if parsed.Timings.PredictedN > 0 {
			gTok = parsed.Timings.PredictedN
		}
	}
	return parsed.Content, pTok, gTok, nil
}

func invocarNuvem(ctx context.Context, client *http.Client, url, modelo, prompt string, tokensEst, maxOut int) (string, int, int, bool, error) {
	apiKey := os.Getenv("GROQ_API_KEY")
	if apiKey == "" {
		return "", 0, 0, false, errors.New("GROQ_API_KEY ausente para chamada em nuvem")
	}

	payload := map[string]interface{}{
		"model": modelo,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
		"temperature": 0.0,
		"max_tokens":  maxOut,
	}
	b, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return "", 0, 0, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, 0, false, fmt.Errorf("erro ao chamar API nuvem (%s): %w", url, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, 0, false, err
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return "", tokensEst, 0, true, fmt.Errorf("HTTP 429 rate limit excedido na nuvem: %s", string(respBytes))
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, 0, false, fmt.Errorf("API nuvem retornou HTTP %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", 0, 0, false, err
	}

	conteudo := ""
	if len(parsed.Choices) > 0 {
		conteudo = parsed.Choices[0].Message.Content
	}
	pTok := parsed.Usage.PromptTokens
	if pTok <= 0 {
		pTok = tokensEst
	}
	gTok := parsed.Usage.CompletionTokens
	if gTok <= 0 {
		gTok = len(conteudo) / 4
	}

	return conteudo, pTok, gTok, false, nil
}

// CalcularResumoPorCondicao agrega os indicadores experimentais por condição ("1", "2", "3", "4").
func CalcularResumoPorCondicao(resultados []ResultadoBenchmark) []ResumoCondicao {
	ordem := []string{}
	mapa := make(map[string]*ResumoCondicao)

	for _, r := range resultados {
		res, ok := mapa[r.Condicao]
		if !ok {
			res = &ResumoCondicao{Condicao: r.Condicao}
			mapa[r.Condicao] = res
			ordem = append(ordem, r.Condicao)
		}
		res.TotalTarefas++
		if r.SucessoAssercoes && r.Erro == "" {
			res.TarefasComSucesso++
		}
		res.ScoreQualidadeMedio += r.ScoreQualidade
		res.LatenciaRoteadorMedia += float64(r.LatenciaRoteadorMS)
		res.LatenciaTotalMedia += float64(r.LatenciaTotalMS)
		res.TotalTokensPrompt += r.TokensPrompt
		res.TotalTokensGerados += r.TokensGerados
		res.CustoTotalUSD += r.CustoEstimadoUSD
		if r.DestinoEscolhido == router.DestinoLocal {
			res.EncaminhadasLocal++
		} else if r.DestinoEscolhido == router.DestinoNuvem {
			res.EncaminhadasNuvem++
		}
		if r.EstouroRateLimit {
			res.EstourosRateLimit++
		}
	}

	var lista []ResumoCondicao
	for _, c := range ordem {
		item := mapa[c]
		if item.TotalTarefas > 0 {
			n := float64(item.TotalTarefas)
			item.TaxaSucessoAssercoes = (float64(item.TarefasComSucesso) / n) * 100.0
			item.ScoreQualidadeMedio = item.ScoreQualidadeMedio / n
			item.LatenciaRoteadorMedia = item.LatenciaRoteadorMedia / n
			item.LatenciaTotalMedia = item.LatenciaTotalMedia / n
		}
		lista = append(lista, *item)
	}
	return lista
}

// ImprimirTabelaResumo exibe no terminal a tabela comparativa consolidada para análise da dissertação.
func ImprimirTabelaResumo(w io.Writer, resultados []ResultadoBenchmark) {
	resumos := CalcularResumoPorCondicao(resultados)
	if len(resumos) == 0 {
		return
	}

	fmt.Fprintln(w, "\n=========================================================================================================")
	fmt.Fprintln(w, "                        RESUMO COMPARATIVO EXPERIMENTAL (MESTRADO SSDAI)")
	fmt.Fprintln(w, "=========================================================================================================")
	fmt.Fprintf(w, "%-10s | %-12s | %-10s | %-12s | %-12s | %-14s | %-12s\n",
		"Condição", "Qualidade", "Acerto(%)", "Rot.Méd(ms)", "Lat.Méd(ms)", "Rota(Loc/Nuv)", "Custo(USD)")
	fmt.Fprintln(w, "---------------------------------------------------------------------------------------------------------")

	for _, r := range resumos {
		fmt.Fprintf(w, "Cond. %-4s | %-12.2f | %8.1f%%  | %10.1f   | %10.1f   | %5d / %-6d | $%-10.6f\n",
			r.Condicao, r.ScoreQualidadeMedio, r.TaxaSucessoAssercoes,
			r.LatenciaRoteadorMedia, r.LatenciaTotalMedia,
			r.EncaminhadasLocal, r.EncaminhadasNuvem, r.CustoTotalUSD)
	}
	fmt.Fprintln(w, "=========================================================================================================")
}
