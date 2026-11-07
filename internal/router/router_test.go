package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ssdai/internal/perfil"
)

// mockTransport intercepta requisições HTTP em memória sem abrir sockets de rede.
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

func TestRoteadorFixoLocalENuvem(t *testing.T) {
	ctx := context.Background()

	rLocal := NovoRoteadorLocalExclusivo()
	decLocal, err := rLocal.Decidir(ctx, "qualquer tarefa", 500)
	if err != nil {
		t.Fatalf("erro inesperado no roteador local exclusivo: %v", err)
	}
	if decLocal.Destino != DestinoLocal || decLocal.Confianca != 1.0 || decLocal.TokensGasto != 0 {
		t.Errorf("decisão local inesperada: %+v", decLocal)
	}

	rNuvem := NovoRoteadorNuvemExclusiva()
	decNuvem, err := rNuvem.Decidir(ctx, "qualquer tarefa", 500)
	if err != nil {
		t.Fatalf("erro inesperado no roteador nuvem exclusiva: %v", err)
	}
	if decNuvem.Destino != DestinoNuvem || decNuvem.Confianca != 1.0 || decNuvem.TokensGasto != 0 {
		t.Errorf("decisão nuvem inesperada: %+v", decNuvem)
	}

	if _, err := NovoRoteadorFixo("invalido"); err == nil {
		t.Error("esperava erro para destino fixo inválido")
	}
}

func TestRoteadorHeuristico(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	p := &perfil.Perfil{
		DataCalibracao:       "2026-11-07 10:00:00",
		ModeloLocal:          "qwen2.5-coder-0.5b.gguf",
		ModeloGroq:           "llama-3.3-70b-versatile",
		LocalPromptTokensSec: 300.0,
		LocalGenTokensSec:    60.0,
		GroqPromptTokensSec:  500.0,
		GroqGenTokensSec:     280.0,
	}

	r := NovoRoteadorHeuristico(OpcoesHeuristicas{
		Perfil:                 p,
		TokensSaidaPadrao:      200,
		RodadasPadrao:          1,
		LimiteLatenciaLocalSeg: 15.0,
		LimiteContextoLocal:    2000,
	})

	// Caso 1: Tarefa curta e direta -> deve escolher "local"
	decSimples, err := r.Decidir(context.Background(), "Extraia o nome e e-mail do texto abaixo.", 300)
	if err != nil {
		t.Fatalf("erro na heurística para tarefa simples: %v", err)
	}
	if decSimples.Destino != DestinoLocal {
		t.Errorf("esperava destino 'local' para tarefa simples, obteve %q (motivo: %s)", decSimples.Destino, decSimples.Motivo)
	}

	// Caso 2: Tarefa agêntica complexa com planejamento e uso de ferramentas -> deve escolher "nuvem"
	decComplexa, err := r.Decidir(context.Background(), "Elabore um planejamento passo a passo com uso de ferramenta e refatoração da arquitetura.", 1200)
	if err != nil {
		t.Fatalf("erro na heurística para tarefa complexa: %v", err)
	}
	if decComplexa.Destino != DestinoNuvem {
		t.Errorf("esperava destino 'nuvem' para tarefa complexa, obteve %q (motivo: %s)", decComplexa.Destino, decComplexa.Motivo)
	}

	// Caso 3: Estouro severo de Rate Limit TPM na nuvem tornando o modo local mais vantajoso
	limites := &perfil.Limites{
		Modelos: map[string]perfil.LimiteModelo{
			"llama-3.3-70b-versatile": {
				RequisicoesPorMinuto: 30,
				TokensPorMinuto:      500, // Limite baixo para forçar penalidade de espera de 60s
				RequisicoesPorDia:    1000,
			},
		},
	}
	if err := perfil.SalvarLimites(limites); err != nil {
		t.Fatalf("falha ao salvar limites de teste: %v", err)
	}

	decRateLimit, err := r.Decidir(context.Background(), "Planejamento com ferramenta", 800)
	if err != nil {
		t.Fatalf("erro na heurística com estouro de TPM: %v", err)
	}
	if decRateLimit.Destino != DestinoLocal {
		t.Errorf("esperava 'local' quando TPM da nuvem estoura, obteve %q (motivo: %s)", decRateLimit.Destino, decRateLimit.Motivo)
	}
}

func TestRoteadorICLCompletion(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	var promptRecebido string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		promptRecebido, _ = body["prompt"].(string)

		w.Header().Set("Content-Type", "application/json")
		resp := map[string]interface{}{
			"content": `{"destino": "nuvem", "confianca": 0.93, "motivo": "exige planejamento agêntico em múltiplas etapas"}`,
			"timings": map[string]interface{}{
				"prompt_n":    420,
				"predicted_n": 28,
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	client := &http.Client{Transport: &mockTransport{handler: handler}}
	r := NovoRoteadorICL(OpcoesICL{
		URLRoteador: "http://mock.local:8080/completion",
		HTTPClient:  client,
	})

	dec, err := r.Decidir(context.Background(), "Planeje a execução de 4 ferramentas em sequência.", 1500)
	if err != nil {
		t.Fatalf("erro inesperado no RoteadorICL: %v", err)
	}

	if dec.Destino != DestinoNuvem {
		t.Errorf("esperava destino 'nuvem', obteve %q", dec.Destino)
	}
	if dec.Confianca != 0.93 {
		t.Errorf("esperava confiança 0.93, obteve %.2f", dec.Confianca)
	}
	if dec.TokensGasto != 448 {
		t.Errorf("esperava TokensGasto=448 (420+28), obteve %d", dec.TokensGasto)
	}
	if !strings.Contains(promptRecebido, "EXEMPLOS DE ROTEAMENTO (IN-CONTEXT LEARNING)") {
		t.Error("prompt enviado ao modelo não contém a seção de exemplos ICL")
	}
}

func TestRoteadorICLChatCompletionsComMarkdown(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]interface{}{
			"choices": []map[string]interface{}{
				{
					"message": map[string]string{
						"content": "Aqui está a análise:\n```json\n{\"destino\": \"local\", \"confianca\": 0.89, \"motivo\": \"extração simples de JSON\"}\n```",
					},
				},
			},
			"usage": map[string]int{
				"prompt_tokens":     380,
				"completion_tokens": 30,
				"total_tokens":      410,
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	client := &http.Client{Transport: &mockTransport{handler: handler}}
	r := NovoRoteadorICL(OpcoesICL{
		URLRoteador:    "http://mock.openai/v1/chat/completions",
		ModeloRoteador: "qwen2.5-coder",
		HTTPClient:     client,
	})

	dec, err := r.Decidir(context.Background(), "Extraia o CPF do texto.", 120)
	if err != nil {
		t.Fatalf("erro inesperado no RoteadorICL via chat completions: %v", err)
	}
	if dec.Destino != DestinoLocal || dec.TokensGasto != 410 {
		t.Errorf("decisão inesperada: %+v", dec)
	}
}

func TestRoteadorICLFallbackParaHeuristico(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content": "resposta sem json valido"}`))
	})

	p := &perfil.Perfil{
		ModeloLocal:          "qwen-local",
		ModeloGroq:           "llama-groq",
		LocalPromptTokensSec: 350.0,
		LocalGenTokensSec:    70.0,
		GroqPromptTokensSec:  500.0,
		GroqGenTokensSec:     280.0,
	}

	heuristico := NovoRoteadorHeuristico(OpcoesHeuristicas{Perfil: p})
	r := NovoRoteadorICL(OpcoesICL{
		URLRoteador:    "http://mock.local/completion",
		HTTPClient:     &http.Client{Transport: &mockTransport{handler: handler}},
		FallbackRouter: heuristico,
	})

	dec, err := r.Decidir(context.Background(), "Formate esta frase.", 100)
	if err != nil {
		t.Fatalf("esperava sucesso via FallbackRouter, obteve erro: %v", err)
	}
	if !strings.Contains(dec.Motivo, "fallback ICL") {
		t.Errorf("esperava indicação de fallback no motivo, obteve: %s", dec.Motivo)
	}
}

func TestSalvarECarregarExemplosICLAtomico(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	custom := []ExemploICL{
		{
			Categoria:      "interpretacao",
			Tarefa:         "Exemplo customizado de teste",
			ContextoTokens: 250,
			Destino:        DestinoLocal,
			Confianca:      0.95,
			Motivo:         "teste unitário de escrita atômica",
		},
	}

	if err := SalvarExemplosICL(custom); err != nil {
		t.Fatalf("erro ao salvar exemplos ICL: %v", err)
	}

	carregados, err := CarregarExemplosICL()
	if err != nil {
		t.Fatalf("erro ao carregar exemplos ICL: %v", err)
	}
	if len(carregados) != 1 || carregados[0].Tarefa != "Exemplo customizado de teste" {
		t.Errorf("exemplos carregados divergem do esperado: %+v", carregados)
	}
}

func TestFactoryNovoRouter(t *testing.T) {
	politicas := []string{"local", "nuvem", "heuristico", "icl"}
	for _, pol := range politicas {
		r, err := NovoRouter(pol, ConfigRouter{})
		if err != nil || r == nil {
			t.Errorf("falha ao criar router para política %q: %v", pol, err)
		}
	}

	if _, err := NovoRouter("inexistente", ConfigRouter{}); err == nil {
		t.Error("esperava erro para política inexistente")
	}
}
