package proxy

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ssdai/internal/perfil"
	"ssdai/internal/router"
)

type mockTransport struct {
	handler http.Handler
}

func (m *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	m.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func TestProxyCondicoes1A4BufferedESSE(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)
	t.Setenv("GROQ_API_KEY", "gsk_chave_teste_proxy")

	p := &perfil.Perfil{
		DataCalibracao:       "2026-11-07 12:00:00",
		ModeloLocal:          "qwen-local-test",
		ModeloGroq:           "llama-groq-test",
		LocalPromptTokensSec: 350.0,
		LocalGenTokensSec:    80.0,
		GroqPromptTokensSec:  500.0,
		GroqGenTokensSec:     280.0,
	}
	if err := perfil.Salvar(p); err != nil {
		t.Fatalf("falha ao salvar perfil de teste: %v", err)
	}

	var ultimoHostRecebido, ultimoModeloRecebido, ultimoAuthRecebido string

	upstreamHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ultimoHostRecebido = r.URL.Host
		ultimoAuthRecebido = r.Header.Get("Authorization")

		var reqBody map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)

		// Se for chamada do RoteadorICL (/completion)
		if strings.HasSuffix(r.URL.Path, "/completion") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"content":"{\"destino\":\"nuvem\",\"confianca\":0.91,\"motivo\":\"planejamento multi-etapas via ICL\"}","timings":{"prompt_n":200,"predicted_n":25}}`))
			return
		}

		ultimoModeloRecebido, _ = reqBody["model"].(string)
		isStream, _ := reqBody["stream"].(bool)

		if isStream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Olá\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\" mundo\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		resp := map[string]interface{}{
			"id":    "chatcmpl-proxy-1",
			"model": ultimoModeloRecebido,
			"choices": []map[string]interface{}{
				{"message": map[string]string{"role": "assistant", "content": "Resposta gerada com sucesso"}},
			},
			"usage": map[string]int{
				"prompt_tokens":     42,
				"completion_tokens": 18,
				"total_tokens":      60,
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	clientMock := &http.Client{Transport: &mockTransport{handler: upstreamHandler}}

	// 1. Testar Condição 1 (Local Exclusivo)
	var logBuf bytes.Buffer
	srv1, err := NovoServidorProxy(ConfigProxy{
		Condicao:   "1",
		URLLocal:   "http://local.backend/v1/chat/completions",
		URLNuvem:   "http://groq.backend/v1/chat/completions",
		HTTPClient: clientMock,
		LogWriter:  &logBuf,
	})
	if err != nil {
		t.Fatalf("erro ao criar ServidorProxy condição 1: %v", err)
	}

	reqPayload := `{"model":"qualquer","messages":[{"role":"user","content":"Olá mundo"}]}`
	req1 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqPayload))
	rec1 := httptest.NewRecorder()
	srv1.Handler().ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("Condição 1 retornou status %d: %s", rec1.Code, rec1.Body.String())
	}
	if ultimoHostRecebido != "local.backend" || ultimoModeloRecebido != "qwen-local-test" {
		t.Errorf("Condição 1 deveria despachar para local.backend (qwen-local-test), obteve host=%s model=%s", ultimoHostRecebido, ultimoModeloRecebido)
	}
	if rec1.Header().Get("X-SSDAI-Destino") != router.DestinoLocal {
		t.Errorf("Header X-SSDAI-Destino esperado 'local', obteve %q", rec1.Header().Get("X-SSDAI-Destino"))
	}

	// 2. Testar Condição 2 (Nuvem Exclusiva + Streaming SSE)
	srv2, err := NovoServidorProxy(ConfigProxy{
		Condicao:   "2",
		URLLocal:   "http://local.backend/v1/chat/completions",
		URLNuvem:   "http://groq.backend/v1/chat/completions",
		HTTPClient: clientMock,
		LogWriter:  &logBuf,
	})
	if err != nil {
		t.Fatalf("erro ao criar ServidorProxy condição 2: %v", err)
	}

	reqStreamPayload := `{"model":"qualquer","stream":true,"messages":[{"role":"user","content":"Teste streaming SSE"}]}`
	req2 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqStreamPayload))
	rec2 := httptest.NewRecorder()
	srv2.Handler().ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("Condição 2 SSE retornou status %d", rec2.Code)
	}
	if ultimoHostRecebido != "groq.backend" || !strings.Contains(ultimoAuthRecebido, "gsk_chave_teste_proxy") {
		t.Errorf("Condição 2 deveria enviar para groq.backend com Bearer key, obteve host=%s auth=%s", ultimoHostRecebido, ultimoAuthRecebido)
	}
	if !strings.Contains(rec2.Body.String(), "data: [DONE]") {
		t.Errorf("Resposta SSE não conteve data: [DONE]: %s", rec2.Body.String())
	}

	// 3. Testar Condição 3 (Regras Heurísticas -> Tarefa simples vai para Local)
	srv3, err := NovoServidorProxy(ConfigProxy{
		Condicao:   "3",
		URLLocal:   "http://local.backend/v1/chat/completions",
		URLNuvem:   "http://groq.backend/v1/chat/completions",
		HTTPClient: clientMock,
		LogWriter:  &logBuf,
	})
	if err != nil {
		t.Fatalf("erro ao criar ServidorProxy condição 3: %v", err)
	}
	req3 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqPayload))
	rec3 := httptest.NewRecorder()
	srv3.Handler().ServeHTTP(rec3, req3)
	if rec3.Header().Get("X-SSDAI-Destino") != router.DestinoLocal {
		t.Errorf("Condição 3 para tarefa simples deveria escolher 'local', obteve %q", rec3.Header().Get("X-SSDAI-Destino"))
	}

	// 4. Testar Condição 4 (Roteamento ICL -> escolhe 'nuvem' conforme mock)
	rotICL := router.NovoRoteadorICL(router.OpcoesICL{
		URLRoteador: "http://local.backend/completion",
		HTTPClient:  clientMock,
	})
	srv4, err := NovoServidorProxy(ConfigProxy{
		Condicao:   "4",
		Roteador:   rotICL,
		URLLocal:   "http://local.backend/v1/chat/completions",
		URLNuvem:   "http://groq.backend/v1/chat/completions",
		HTTPClient: clientMock,
		LogWriter:  &logBuf,
	})
	if err != nil {
		t.Fatalf("erro ao criar ServidorProxy condição 4: %v", err)
	}
	req4 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"messages":[{"role":"user","content":"Planeje migração em etapas"}]}`))
	rec4 := httptest.NewRecorder()
	srv4.Handler().ServeHTTP(rec4, req4)
	if rec4.Header().Get("X-SSDAI-Destino") != router.DestinoNuvem {
		t.Errorf("Condição 4 ICL deveria escolher 'nuvem', obteve %q", rec4.Header().Get("X-SSDAI-Destino"))
	}
	hist := srv4.Historico()
	if len(hist) != 1 || hist[0].TokensRoteador != 225 {
		t.Errorf("Histórico de métricas da Condição 4 inesperado: %+v", hist)
	}
}

func TestProxyEndpointsAuxiliares(t *testing.T) {
	srv, err := NovoServidorProxy(ConfigProxy{Condicao: "1"})
	if err != nil {
		t.Fatalf("erro ao criar proxy: %v", err)
	}

	recHealth := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
	if recHealth.Code != http.StatusOK || !strings.Contains(recHealth.Body.String(), `"status":"ok"`) {
		t.Errorf("resposta inesperada em /health: %d %s", recHealth.Code, recHealth.Body.String())
	}

	recModels := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recModels, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if recModels.Code != http.StatusOK || !strings.Contains(recModels.Body.String(), "ssdai-router") {
		t.Errorf("resposta inesperada em /v1/models: %d %s", recModels.Code, recModels.Body.String())
	}
}
