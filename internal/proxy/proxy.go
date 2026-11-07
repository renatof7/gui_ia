package proxy

import (
	"bufio"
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
	"sync"
	"time"

	"ssdai/internal/iniciar"
	"ssdai/internal/perfil"
	"ssdai/internal/router"
)

// Constantes padrão do Servidor Proxy HTTP OpenAI-Compatible.
const (
	EnderecoPadraoProxy = "127.0.0.1:8088"
	URLLocalChatPadrao  = "http://127.0.0.1:8080/v1/chat/completions"
	URLGroqChatPadrao   = "https://api.groq.com/openai/v1/chat/completions"
)

// ConfigProxy reúne os parâmetros de operação do servidor proxy experimental.
type ConfigProxy struct {
	// Endereco de escuta local (ex: "127.0.0.1:8088")
	Endereco string
	// Condicao experimental ativa: "1" (local), "2" (nuvem), "3" (heuristico/regras), "4" (icl)
	Condicao string
	// Roteador pré-configurado (se nulo, será instanciado automaticamente a partir de Condicao)
	Roteador router.Router
	// URLLocal aponta para o endpoint chat/completions do llama-server
	URLLocal string
	// URLNuvem aponta para o endpoint chat/completions da Groq API
	URLNuvem string
	// ModeloLocal define o nome do modelo enviado ao llama-server
	ModeloLocal string
	// ModeloNuvem define o nome do modelo enviado à Groq API
	ModeloNuvem string
	// HTTPClient permite injetar transporte em memória nos testes unitários
	HTTPClient *http.Client
	// LogWriter recebe os logs estruturados de cada requisição atendida (padrão: os.Stdout)
	LogWriter io.Writer
}

// MetricaRequisicao registra os dados observados em uma requisição processada pelo proxy.
type MetricaRequisicao struct {
	Timestamp          string  `json:"timestamp"`
	Condicao           string  `json:"condicao"`
	Destino            string  `json:"destino"`
	ModeloAtendido     string  `json:"modelo_atendido"`
	ConfiancaRoteador  float64 `json:"confianca_roteador"`
	MotivoRoteador     string  `json:"motivo_roteador"`
	LatenciaRoteadorMS int64   `json:"latencia_roteador_ms"`
	LatenciaTotalMS    int64   `json:"latencia_total_ms"`
	TokensRoteador     int     `json:"tokens_roteador"`
	TokensPrompt       int     `json:"tokens_prompt"`
	TokensGerados      int     `json:"tokens_gerados"`
	Streaming          bool    `json:"streaming"`
	StatusHTTP         int     `json:"status_http"`
}

// ServidorProxy encapsula o servidor HTTP compatível com OpenAI e suas métricas acumuladas.
type ServidorProxy struct {
	cfg       ConfigProxy
	roteador  router.Router
	mu        sync.Mutex
	historico []MetricaRequisicao
}

// NormalizarCondicao mapeia "1", "2", "3", "4" ou nomes equivalentes para a política correspondente.
func NormalizarCondicao(cond string) (string, string, error) {
	c := strings.ToLower(strings.TrimSpace(cond))
	switch c {
	case "1", "local", "local_exclusivo":
		return "1", router.PoliticaLocalExclusivo, nil
	case "2", "nuvem", "groq", "nuvem_exclusiva":
		return "2", router.PoliticaNuvemExclusiva, nil
	case "3", "heuristico", "regras", "heuristica":
		return "3", router.PoliticaHeuristica, nil
	case "4", "icl", "in-context", "in_context_learning":
		return "4", router.PoliticaICL, nil
	default:
		return "", "", fmt.Errorf("condição experimental inválida %q (use 1=Local, 2=Nuvem, 3=Regras, 4=ICL)", cond)
	}
}

// NovoServidorProxy valida a configuração e instancia o ServidorProxy pronto para uso.
func NovoServidorProxy(cfg ConfigProxy) (*ServidorProxy, error) {
	if strings.TrimSpace(cfg.Endereco) == "" {
		cfg.Endereco = EnderecoPadraoProxy
	}
	if strings.TrimSpace(cfg.Condicao) == "" {
		cfg.Condicao = "3"
	}

	condID, politica, err := NormalizarCondicao(cfg.Condicao)
	if err != nil {
		return nil, err
	}
	cfg.Condicao = condID

	if strings.TrimSpace(cfg.URLLocal) == "" {
		cfg.URLLocal = URLLocalChatPadrao
	}
	if strings.TrimSpace(cfg.URLNuvem) == "" {
		cfg.URLNuvem = URLGroqChatPadrao
	}

	// Carrega nomes de modelos do perfil se não tiverem sido informados
	if cfg.ModeloLocal == "" || cfg.ModeloNuvem == "" {
		if p, errP := perfil.Carregar(); errP == nil && p != nil {
			if cfg.ModeloLocal == "" {
				cfg.ModeloLocal = p.ModeloLocal
			}
			if cfg.ModeloNuvem == "" {
				cfg.ModeloNuvem = p.ModeloGroq
			}
		}
	}
	if cfg.ModeloLocal == "" {
		cfg.ModeloLocal = "qwen2.5-coder-local"
	}
	if cfg.ModeloNuvem == "" {
		cfg.ModeloNuvem = "llama-3.3-70b-versatile"
	}

	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 180 * time.Second}
	}
	if cfg.LogWriter == nil {
		cfg.LogWriter = os.Stdout
	}

	rot := cfg.Roteador
	if rot == nil {
		heurFallback := router.NovoRoteadorHeuristico(router.OpcoesHeuristicas{})
		r, errR := router.NovoRouter(politica, router.ConfigRouter{
			ICL: router.OpcoesICL{
				HTTPClient:     cfg.HTTPClient,
				FallbackRouter: heurFallback,
			},
		})
		if errR != nil {
			return nil, errR
		}
		rot = r
	}

	return &ServidorProxy{
		cfg:      cfg,
		roteador: rot,
	}, nil
}

// Handler retorna o http.Handler com as rotas compatíveis com a API da OpenAI.
func (s *ServidorProxy) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", s.handleChatCompletions)
	mux.HandleFunc("/chat/completions", s.handleChatCompletions)
	mux.HandleFunc("/v1/models", s.handleModels)
	mux.HandleFunc("/health", s.handleHealth)
	return mux
}

// Iniciar sobe o http.Server bloqueante e o encerra graciosamente quando ctx for cancelado.
func (s *ServidorProxy) Iniciar(ctx context.Context) error {
	srv := &http.Server{
		Addr:    s.cfg.Endereco,
		Handler: s.Handler(),
	}

	errCh := make(chan error, 1)
	go func() {
		fmt.Fprintf(s.cfg.LogWriter, "[PROXY] Escutando em http://%s/v1 (Condição Experimental %s)\n", s.cfg.Endereco, s.cfg.Condicao)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		return err
	}
}

// Historico retorna uma cópia thread-safe das métricas registradas pelo proxy.
func (s *ServidorProxy) Historico() []MetricaRequisicao {
	s.mu.Lock()
	defer s.mu.Unlock()
	copia := make([]MetricaRequisicao, len(s.historico))
	copy(copia, s.historico)
	return copia
}

func (s *ServidorProxy) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(fmt.Sprintf(`{"status":"ok","condicao":%q}`, s.cfg.Condicao)))
}

func (s *ServidorProxy) handleModels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]interface{}{
		"object": "list",
		"data": []map[string]interface{}{
			{"id": "ssdai-router", "object": "model", "owned_by": "ssdai"},
			{"id": s.cfg.ModeloLocal, "object": "model", "owned_by": "local"},
			{"id": s.cfg.ModeloNuvem, "object": "model", "owned_by": "groq"},
		},
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// extrairPromptETokens extrai a última mensagem do usuário para avaliação semântica do roteador
// (evitando que o system prompt fixo do agente contamine a detecção de complexidade)
// e calcula os tokens do prompt do usuário.
func extrairPromptETokens(payload map[string]interface{}) (string, int, bool) {
	streaming, _ := payload["stream"].(bool)
	var ultimaMsgUsuario string
	var todasMsgs strings.Builder

	if msgs, ok := payload["messages"].([]interface{}); ok {
		for _, m := range msgs {
			if msgMap, okMap := m.(map[string]interface{}); okMap {
				role, _ := msgMap["role"].(string)
				content := extrairTextoConteudo(msgMap["content"])
				if content != "" {
					todasMsgs.WriteString(content)
					todasMsgs.WriteString("\n")
					if role == "user" {
						ultimaMsgUsuario = content
					}
				}
			}
		}
	} else if p, ok := payload["prompt"].(string); ok {
		ultimaMsgUsuario = p
		todasMsgs.WriteString(p)
	}

	textoAvaliado := strings.TrimSpace(removerTagsAgente(ultimaMsgUsuario))
	if textoAvaliado == "" {
		textoAvaliado = strings.TrimSpace(removerTagsAgente(todasMsgs.String()))
	}

	tokens := len(textoAvaliado) / 4
	if tokens < 10 {
		tokens = 10
	}
	return textoAvaliado, tokens, streaming
}

// removerTagsAgente remove blocos internos (<system-reminder>, <env>) injetados por agentes como o OpenCode.
func removerTagsAgente(s string) string {
	tags := []struct{ abre, fecha string }{
		{"<system-reminder>", "</system-reminder>"},
		{"<env>", "</env>"},
	}
	for _, t := range tags {
		for {
			ini := strings.Index(s, t.abre)
			if ini == -1 {
				break
			}
			fim := strings.Index(s[ini:], t.fecha)
			if fim == -1 {
				s = s[:ini]
				break
			}
			s = s[:ini] + s[ini+fim+len(t.fecha):]
		}
	}
	return strings.TrimSpace(s)
}

// ehSystemPromptDeAgente detecta instruções internas de agentes (como OpenCode) que confundem SLMs de 0.5B.
func ehSystemPromptDeAgente(texto string) bool {
	if len(texto) > 200 {
		return true
	}
	lower := strings.ToLower(texto)
	return strings.Contains(lower, "opencode") ||
		strings.Contains(lower, "mcp") ||
		strings.Contains(lower, "<env>") ||
		strings.Contains(lower, "cli tool") ||
		strings.Contains(lower, "coding agent")
}

// construirContextoWorkspace lê a estrutura real da pasta aberta (perfil.Raiz()) e,
// caso a conversa mencione o projeto, a pasta ou arquivos específicos, retorna o contexto
// formatado para ser anexado diretamente à mensagem do usuário (onde modelos locais prestam total atenção).
func construirContextoWorkspace(historicoUsuario, ultimaMsgUsuario string) string {
	raiz := perfil.Raiz()
	lowerHist := strings.ToLower(historicoUsuario)
	lowerUltima := strings.ToLower(ultimaMsgUsuario)

	var arquivos []string
	var arquivosCitados []string

	_ = filepath.WalkDir(raiz, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		nome := d.Name()
		if d.IsDir() {
			if nome == ".git" || nome == ".tools" || nome == "bin" || nome == "models" || nome == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, errRel := filepath.Rel(raiz, path)
		if errRel != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if strings.Count(relSlash, "/") > 3 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(nome))
		if ext == ".go" || ext == ".md" || ext == ".json" || ext == ".mod" || ext == ".ps1" {
			arquivos = append(arquivos, relSlash)
			if strings.Contains(lowerUltima, strings.ToLower(nome)) || strings.Contains(lowerHist, strings.ToLower(nome)) {
				arquivosCitados = append(arquivosCitados, path)
			}
		}
		return nil
	})

	querVisaoProjeto := strings.Contains(lowerHist, "projeto") ||
		strings.Contains(lowerHist, "pasta") ||
		strings.Contains(lowerHist, "reposit") ||
		strings.Contains(lowerHist, "arquiv") ||
		strings.Contains(lowerHist, "opini") ||
		strings.Contains(lowerHist, "olhada") ||
		strings.Contains(lowerHist, "analis") ||
		strings.Contains(lowerHist, "acha") ||
		strings.Contains(lowerHist, "estrutur") ||
		strings.Contains(lowerHist, "resum") ||
		strings.Contains(lowerHist, "expliq") ||
		strings.Contains(lowerHist, "funciona")

	if !querVisaoProjeto && len(arquivosCitados) == 0 {
		return ""
	}

	if len(arquivosCitados) == 0 {
		readmePath := filepath.Join(raiz, "README.md")
		if _, err := os.Stat(readmePath); err == nil {
			arquivosCitados = append(arquivosCitados, readmePath)
		}
		mainPath := filepath.Join(raiz, "main.go")
		if _, err := os.Stat(mainPath); err == nil {
			arquivosCitados = append(arquivosCitados, mainPath)
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("DADOS REAIS DA PASTA ABERTA NO OPENCODE (%s):\n", raiz))
	if len(arquivos) > 0 {
		if len(arquivos) > 30 {
			arquivos = arquivos[:30]
		}
		sb.WriteString("Estrutura de arquivos do projeto: ")
		sb.WriteString(strings.Join(arquivos, ", "))
		sb.WriteString("\n\n")
	}

	for i, arqPath := range arquivosCitados {
		if i >= 2 {
			break
		}
		dados, err := os.ReadFile(arqPath)
		if err != nil {
			continue
		}
		trecho := string(dados)
		if len(trecho) > 1600 {
			trecho = trecho[:1600] + "\n... [truncado]"
		}
		rel, _ := filepath.Rel(raiz, arqPath)
		sb.WriteString(fmt.Sprintf("--- Arquivo %s ---\n%s\n\n", filepath.ToSlash(rel), trecho))
	}

	return sb.String()
}

// otimizarPayloadParaLocal enxuga definições pesadas de ferramentas (tools) e system prompts
// gigantes de agentes (como OpenCode) quando a requisição vai para o modelo local (SLM em CPU),
// injetando automaticamente o conteúdo real da pasta aberta diretamente na mensagem do usuário.
func otimizarPayloadParaLocal(payload map[string]interface{}) {
	delete(payload, "tools")
	delete(payload, "tool_choice")
	delete(payload, "parallel_tool_calls")
	delete(payload, "functions")
	payload["cache_prompt"] = false

	msgsRaw, ok := payload["messages"].([]interface{})
	if !ok {
		return
	}

	var todasMsgsUsuario strings.Builder
	var ultimaMsgUsuario string
	veioDeAgente := false

	for _, m := range msgsRaw {
		if msgMap, okMap := m.(map[string]interface{}); okMap {
			role, _ := msgMap["role"].(string)
			texto := extrairTextoConteudo(msgMap["content"])
			if (role == "system" || role == "developer") && ehSystemPromptDeAgente(texto) {
				veioDeAgente = true
			}
			if role == "user" {
				limpo := removerTagsAgente(texto)
				todasMsgsUsuario.WriteString(limpo)
				todasMsgsUsuario.WriteString(" ")
				ultimaMsgUsuario = limpo
			}
		}
	}

	var novasMsgs []interface{}
	systemAdicionado := false

	for _, m := range msgsRaw {
		msgMap, ok := m.(map[string]interface{})
		if !ok {
			continue
		}
		role, _ := msgMap["role"].(string)
		texto := extrairTextoConteudo(msgMap["content"])

		switch role {
		case "system", "developer":
			if ehSystemPromptDeAgente(texto) {
				if !systemAdicionado {
					novasMsgs = append(novasMsgs, map[string]interface{}{
						"role":    "system",
						"content": "Você é um engenheiro de software sênior analisando o código do usuário no OpenCode. Nunca peça para o usuário fornecer informações se o código já estiver presente na mensagem; analise diretamente a arquitetura, os pacotes e dê sua avaliação técnica detalhada em português.",
					})
					systemAdicionado = true
				}
			} else if strings.TrimSpace(texto) != "" {
				novasMsgs = append(novasMsgs, map[string]interface{}{
					"role":    "system",
					"content": texto,
				})
				systemAdicionado = true
			}
		case "user":
			textoLimpo := removerTagsAgente(texto)
			if textoLimpo == "" {
				textoLimpo = texto
			}
			novasMsgs = append(novasMsgs, map[string]interface{}{
				"role":    "user",
				"content": textoLimpo,
			})
		case "assistant":
			trim := strings.TrimSpace(texto)
			// Ignora mensagens anteriores do assistente que sejam alucinações ou recusas antigas do 0.5B
			if trim != "" &&
				!strings.HasPrefix(trim, `{ "name":`) &&
				!strings.HasPrefix(trim, `{"name":`) &&
				!strings.Contains(trim, "list_mcp_resources") &&
				!strings.Contains(trim, "Não tenho capacidade de navegar") &&
				!strings.Contains(trim, "você pode consultar e analisar") &&
				!strings.Contains(trim, "forneça mais informações sobre o projeto") {
				novasMsgs = append(novasMsgs, map[string]interface{}{
					"role":    "assistant",
					"content": trim,
				})
			}
		}
	}

	// Se a requisição veio do OpenCode e o usuário perguntou sobre o projeto/pasta/arquivos,
	// injeta os dados reais da pasta aberta diretamente na última mensagem "user"
	if veioDeAgente && len(novasMsgs) > 0 {
		ctxProjeto := construirContextoWorkspace(todasMsgsUsuario.String(), ultimaMsgUsuario)
		if ctxProjeto != "" {
			for i := len(novasMsgs) - 1; i >= 0; i-- {
				if msgMap, okMap := novasMsgs[i].(map[string]interface{}); okMap {
					if r, _ := msgMap["role"].(string); r == "user" {
						perguntaOriginal, _ := msgMap["content"].(string)
						msgMap["content"] = fmt.Sprintf("%s\nCom base nos arquivos reais do projeto acima, responda detalhadamente: %s", ctxProjeto, perguntaOriginal)
						break
					}
				}
			}
		}
	}

	if len(novasMsgs) > 0 {
		payload["messages"] = novasMsgs
	}
}

// extrairTextoConteudo suporta tanto content string quanto array de blocos [{"type":"text","text":"..."}] (usado pelo OpenCode).
func extrairTextoConteudo(raw interface{}) string {
	switch v := raw.(type) {
	case string:
		return v
	case []interface{}:
		var sb strings.Builder
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				if txt, okT := m["text"].(string); okT {
					sb.WriteString(txt)
					sb.WriteString(" ")
				}
			}
		}
		return strings.TrimSpace(sb.String())
	default:
		return ""
	}
}

func (s *ServidorProxy) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"metodo nao permitido, use POST"}`, http.StatusMethodNotAllowed)
		return
	}

	inicioTotal := time.Now()

	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, `{"error":"falha ao ler corpo da requisicao"}`, http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	var payload map[string]interface{}
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		http.Error(w, `{"error":"JSON invalido no payload"}`, http.StatusBadRequest)
		return
	}

	promptConsolidado, tokensEstimados, isStream := extrairPromptETokens(payload)

	// 1. Consulta o Router da condição experimental ativa
	decisao, err := s.roteador.Decidir(r.Context(), promptConsolidado, tokensEstimados)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"falha no roteador: %s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	// 2. Verifica disponibilidade de chave da nuvem caso o destino seja "nuvem"
	apiKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
	headerAuthCliente := strings.TrimSpace(r.Header.Get("Authorization"))
	ehGroqReal := strings.Contains(strings.ToLower(s.cfg.URLNuvem), "groq.com")

	temChaveValida := false
	if ehGroqReal {
		temChaveValida = strings.HasPrefix(apiKey, "gsk_") || strings.HasPrefix(headerAuthCliente, "Bearer gsk_")
	} else {
		temChaveValida = apiKey != "" || (headerAuthCliente != "" &&
			!strings.EqualFold(headerAuthCliente, "Bearer ssdai-local") &&
			!strings.EqualFold(headerAuthCliente, "Bearer local") &&
			!strings.EqualFold(headerAuthCliente, "Bearer ollama"))
	}

	if decisao.Destino == router.DestinoNuvem && !temChaveValida && s.cfg.Condicao != "2" {
		fmt.Fprintf(s.cfg.LogWriter, "[PROXY] Aviso: Roteador escolheu NUVEM, mas nenhuma chave gsk_ válida da Groq foi encontrada. Redirecionando automaticamente para LOCAL.\n")
		decisao.Destino = router.DestinoLocal
		decisao.Motivo = "[fallback p/ local: sem GROQ_API_KEY] " + decisao.Motivo
	}

	// 3. Define URL de destino, cabeçalho de autenticação e modelo correspondente
	var urlDestino, modeloEscolhido, authHeader string
	if decisao.Destino == router.DestinoLocal {
		urlDestino = s.cfg.URLLocal
		modeloEscolhido = s.cfg.ModeloLocal
		otimizarPayloadParaLocal(payload)
	} else {
		urlDestino = s.cfg.URLNuvem
		modeloEscolhido = s.cfg.ModeloNuvem
		if apiKey == "" {
			authHeader = headerAuthCliente
		} else {
			authHeader = "Bearer " + apiKey
		}
	}

	payload["model"] = modeloEscolhido
	novoBody, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, `{"error":"falha ao recodificar payload"}`, http.StatusInternalServerError)
		return
	}

	reqUpstream, err := http.NewRequestWithContext(r.Context(), http.MethodPost, urlDestino, bytes.NewReader(novoBody))
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"falha ao criar requisicao upstream: %s"}`, err.Error()), http.StatusInternalServerError)
		return
	}
	reqUpstream.Header.Set("Content-Type", "application/json")
	if authHeader != "" {
		reqUpstream.Header.Set("Authorization", authHeader)
	}

	respUpstream, err := s.cfg.HTTPClient.Do(reqUpstream)
	// Fallback resiliente: se NUVEM falhar na rede ou devolver erro HTTP >= 400 nas condições híbridas (3 ou 4), redireciona para LOCAL
	if (err != nil || (respUpstream != nil && respUpstream.StatusCode >= 400)) && decisao.Destino == router.DestinoNuvem && s.cfg.Condicao != "2" {
		statusErr := 0
		if respUpstream != nil {
			statusErr = respUpstream.StatusCode
			_ = respUpstream.Body.Close()
		}
		fmt.Fprintf(s.cfg.LogWriter, "[PROXY] Aviso: Backend NUVEM retornou erro (status=%d, err=%v). Fazendo fallback automático para LOCAL...\n", statusErr, err)
		decisao.Destino = router.DestinoLocal
		decisao.Motivo = fmt.Sprintf("[fallback p/ local após erro HTTP %d na nuvem] %s", statusErr, decisao.Motivo)
		urlDestino = s.cfg.URLLocal
		modeloEscolhido = s.cfg.ModeloLocal
		otimizarPayloadParaLocal(payload)
		payload["model"] = modeloEscolhido
		if bodyFallback, errM := json.Marshal(payload); errM == nil {
			if reqFallback, errReq := http.NewRequestWithContext(r.Context(), http.MethodPost, urlDestino, bytes.NewReader(bodyFallback)); errReq == nil {
				reqFallback.Header.Set("Content-Type", "application/json")
				respUpstream, err = s.cfg.HTTPClient.Do(reqFallback)
			}
		}
	}

	// Auto-recuperação do llama-server local caso a porta 8080 esteja fechada
	if err != nil && decisao.Destino == router.DestinoLocal && s.cfg.URLLocal == URLLocalChatPadrao {
		fmt.Fprintf(s.cfg.LogWriter, "[PROXY] Aviso: llama-server local desligado (%v). Iniciando automaticamente...\n", err)
		if _, errInit := iniciar.IniciarLlamaServerSeNecessario(context.Background(), nil); errInit == nil {
			if bodyRetry, errM := json.Marshal(payload); errM == nil {
				if reqRetry, errReq := http.NewRequestWithContext(r.Context(), http.MethodPost, urlDestino, bytes.NewReader(bodyRetry)); errReq == nil {
					reqRetry.Header.Set("Content-Type", "application/json")
					respUpstream, err = s.cfg.HTTPClient.Do(reqRetry)
				}
			}
		}
	}

	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"falha ao comunicar com backend %s (%s): %s"}`, decisao.Destino, urlDestino, err.Error()), http.StatusBadGateway)
		return
	}
	defer respUpstream.Body.Close()

	// Copia cabeçalhos relevantes do backend e adiciona metadados experimentais do ssdai
	for k, vals := range respUpstream.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("X-SSDAI-Condicao", s.cfg.Condicao)
	w.Header().Set("X-SSDAI-Destino", decisao.Destino)
	w.Header().Set("X-SSDAI-Modelo", modeloEscolhido)
	w.Header().Set("X-SSDAI-Latencia-Roteador-MS", fmt.Sprintf("%d", decisao.LatenciaMS))

	tokensPrompt := tokensEstimados
	tokensGerados := 0

	if isStream || strings.Contains(respUpstream.Header.Get("Content-Type"), "text/event-stream") {
		w.WriteHeader(respUpstream.StatusCode)
		flusher, canFlush := w.(http.Flusher)
		scanner := bufio.NewScanner(respUpstream.Body)
		// Aumenta buffer para linhas SSE grandes
		buf := make([]byte, 0, 64*1024)
		scanner.Buffer(buf, 1024*1024)

		for scanner.Scan() {
			linha := scanner.Text()
			_, _ = fmt.Fprintf(w, "%s\n", linha)
			if canFlush {
				flusher.Flush()
			}
			if strings.HasPrefix(linha, "data: ") && linha != "data: [DONE]" {
				tokensGerados++
			}
		}
	} else {
		respBytes, errRead := io.ReadAll(respUpstream.Body)
		if errRead != nil {
			http.Error(w, `{"error":"falha ao ler resposta do backend"}`, http.StatusBadGateway)
			return
		}

		// Extrai contagem exata de tokens do JSON de resposta (se presente em usage)
		var parsedUsage struct {
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(respBytes, &parsedUsage) == nil {
			if parsedUsage.Usage.PromptTokens > 0 {
				tokensPrompt = parsedUsage.Usage.PromptTokens
			}
			if parsedUsage.Usage.CompletionTokens > 0 {
				tokensGerados = parsedUsage.Usage.CompletionTokens
			}
		}
		if tokensGerados == 0 && len(respBytes) > 0 {
			tokensGerados = len(respBytes) / 4
		}

		w.WriteHeader(respUpstream.StatusCode)
		_, _ = w.Write(respBytes)
	}

	latenciaTotalMS := time.Since(inicioTotal).Milliseconds()

	metrica := MetricaRequisicao{
		Timestamp:          time.Now().Format(time.RFC3339),
		Condicao:           s.cfg.Condicao,
		Destino:            decisao.Destino,
		ModeloAtendido:     modeloEscolhido,
		ConfiancaRoteador:  decisao.Confianca,
		MotivoRoteador:     decisao.Motivo,
		LatenciaRoteadorMS: decisao.LatenciaMS,
		LatenciaTotalMS:    latenciaTotalMS,
		TokensRoteador:     decisao.TokensGasto,
		TokensPrompt:       tokensPrompt,
		TokensGerados:      tokensGerados,
		Streaming:          isStream,
		StatusHTTP:         respUpstream.StatusCode,
	}

	s.mu.Lock()
	s.historico = append(s.historico, metrica)
	s.mu.Unlock()

	fmt.Fprintf(s.cfg.LogWriter,
		"[PROXY] Condição=%s | Destino=%s (%s) | Roteador=%dms (%d tok) | Total=%dms | Prompt=%d tok | Saída=%d tok | Stream=%v | Status=%d\n",
		metrica.Condicao, strings.ToUpper(metrica.Destino), metrica.ModeloAtendido,
		metrica.LatenciaRoteadorMS, metrica.TokensRoteador, metrica.LatenciaTotalMS,
		metrica.TokensPrompt, metrica.TokensGerados, metrica.Streaming, metrica.StatusHTTP)
}
