package benchmark

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestAvaliarAssercoesECustoUSD(t *testing.T) {
	assercao := AssercaoTarefa{
		TermosObrigatorios:      []string{"nome", "email"},
		TermosProibidos:         []string{"erro_fatal"},
		ExigirJSONValido:        true,
		TamanhoMinimoCaracteres: 15,
	}

	ok, score := AvaliarAssercoes(`{"nome":"Ana","email":"ana@teste.com"}`, assercao)
	if !ok || score != 1.0 {
		t.Errorf("esperava sucesso total (1.0), obteve ok=%v score=%.2f", ok, score)
	}

	okFalha, scoreFalha := AvaliarAssercoes(`texto sem json`, assercao)
	if okFalha || scoreFalha >= 1.0 {
		t.Errorf("esperava falha nas asserções, obteve ok=%v score=%.2f", okFalha, scoreFalha)
	}

	if custoLocal := CalcularCustoUSD(router.DestinoLocal, 5000, 1000); custoLocal != 0.0 {
		t.Errorf("custo local deveria ser 0.0, obteve %f", custoLocal)
	}
	if custoNuvem := CalcularCustoUSD(router.DestinoNuvem, 10000, 2000); custoNuvem <= 0.0 {
		t.Errorf("custo nuvem deveria ser > 0, obteve %f", custoNuvem)
	}
}

func TestExecutarBenchmarkTodasCondicoesESalvarJSONL(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)
	t.Setenv("GROQ_API_KEY", "gsk_bench_test_key")

	p := &perfil.Perfil{
		DataCalibracao:       "2026-11-07 12:00:00",
		ModeloLocal:          "qwen2.5-local",
		ModeloGroq:           "llama-3.3-70b-groq",
		LocalPromptTokensSec: 380.0,
		LocalGenTokensSec:    75.0,
		GroqPromptTokensSec:  500.0,
		GroqGenTokensSec:     280.0,
	}

	dataset := []TarefaBenchmark{
		{
			ID:             "task_1_bugfix",
			Tipo:           "bugfix",
			Prompt:         "Corrija o ponteiro nulo usando if u == nil { return }.",
			ContextoTokens: 200,
			MaxTokensSaida: 60,
			Assercoes: AssercaoTarefa{
				TermosObrigatorios: []string{"nil", "return"},
			},
		},
		{
			ID:             "task_2_refactor",
			Tipo:           "refactor",
			Prompt:         "Elabore um planejamento em etapas com uso de ferramenta para refatorar a arquitetura.",
			ContextoTokens: 1600,
			MaxTokensSaida: 100,
			Assercoes: AssercaoTarefa{
				TermosObrigatorios: []string{"arquitetura", "interface"},
			},
		},
	}

	caminhoDataset := filepath.Join(dir, "dataset_teste.json")
	dadosDS, _ := json.MarshalIndent(dataset, "", "  ")
	if err := os.WriteFile(caminhoDataset, dadosDS, 0644); err != nil {
		t.Fatalf("erro ao gravar dataset de teste: %v", err)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		promptStr, _ := body["prompt"].(string)

		w.Header().Set("Content-Type", "application/json")

		// Se for chamada do RoteadorICL
		if strings.Contains(promptStr, "EXEMPLOS DE ROTEAMENTO (IN-CONTEXT LEARNING)") {
			destino := "local"
			if strings.Contains(promptStr, "Solicitação: Elabore um planejamento em etapas") {
				destino = "nuvem"
			}
			_, _ = w.Write([]byte(`{"content":"{\"destino\":\"` + destino + `\",\"confianca\":0.92,\"motivo\":\"decisao ICL mock\"}","timings":{"prompt_n":300,"predicted_n":20}}`))
			return
		}

		// Se for chamada para Nuvem (/chat/completions)
		if strings.Contains(r.URL.Path, "/chat/completions") {
			resp := map[string]interface{}{
				"choices": []map[string]interface{}{
					{"message": map[string]string{"content": "Plano de arquitetura modular com interface e verificação if u == nil return."}},
				},
				"usage": map[string]int{
					"prompt_tokens":     250,
					"completion_tokens": 45,
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		// Chamada para Local (/completion)
		resp := map[string]interface{}{
			"content": "Correção aplicada: if u == nil { return } na arquitetura com interface.",
			"timings": map[string]int{
				"prompt_n":    200,
				"predicted_n": 35,
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	caminhoSaida := filepath.Join(dir, "resultado_teste.jsonl")
	var outBuf bytes.Buffer

	resultados, err := ExecutarBenchmark(context.Background(), OpcoesBenchmark{
		CaminhoDataset: caminhoDataset,
		Condicao:       "all",
		CaminhoSaida:   caminhoSaida,
		URLLocal:       "http://local.mock/completion",
		URLNuvem:       "http://groq.mock/v1/chat/completions",
		URLRoteadorICL: "http://local.mock/completion",
		Perfil:         p,
		HTTPClient:     &http.Client{Transport: &mockTransport{handler: handler}},
		OutWriter:      &outBuf,
	})
	if err != nil {
		t.Fatalf("erro ao executar benchmark nas 4 condições: %v", err)
	}

	// 4 condições x 2 tarefas = 8 resultados
	if len(resultados) != 8 {
		t.Fatalf("esperava 8 resultados (4 condições x 2 tarefas), obteve %d", len(resultados))
	}

	// Verifica se o arquivo JSONL foi criado e contém 8 linhas válidas
	conteudoJSONL, err := os.ReadFile(caminhoSaida)
	if err != nil {
		t.Fatalf("falha ao ler arquivo JSONL de saída: %v", err)
	}
	linhas := strings.Split(strings.TrimSpace(string(conteudoJSONL)), "\n")
	if len(linhas) != 8 {
		t.Errorf("esperava 8 linhas no JSONL, obteve %d", len(linhas))
	}

	resumos := CalcularResumoPorCondicao(resultados)
	if len(resumos) != 4 {
		t.Fatalf("esperava 4 resumos de condição, obteve %d", len(resumos))
	}

	// Condição 3 (Heurístico) e Condição 4 (ICL) devem ter dividido 1 tarefa para Local e 1 para Nuvem
	for _, r := range resumos {
		if r.Condicao == "3" || r.Condicao == "4" {
			if r.EncaminhadasLocal != 1 || r.EncaminhadasNuvem != 1 {
				t.Errorf("Condição %s deveria encaminhar 1 local e 1 nuvem, obteve local=%d nuvem=%d",
					r.Condicao, r.EncaminhadasLocal, r.EncaminhadasNuvem)
			}
		}
	}
}
