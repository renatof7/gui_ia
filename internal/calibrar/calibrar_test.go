package calibrar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ssdai/internal/perfil"
)

// mockTransport intercepta requisições HTTP e executa o handler diretamente em memória,
// sem abrir sockets de rede TCP (evitando bloqueios de sandbox/firewall no Windows).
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

func TestGerarPrompt(t *testing.T) {
	p50 := GerarPrompt(50)
	if len(p50) == 0 {
		t.Fatal("esperava prompt não vazio para 50 tokens")
	}

	p200 := GerarPrompt(200)
	if len(p200) <= len(p50) {
		t.Fatalf("prompt de 200 tokens (%d chars) deveria ser maior que de 50 tokens (%d chars)", len(p200), len(p50))
	}

	pNeg := GerarPrompt(-10)
	if len(pNeg) == 0 {
		t.Fatal("esperava prompt padrão para tamanho negativo")
	}
}

func TestCalibrarLocalSucesso(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/completion":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			resp := RespostaLlamaCompletion{
				Content: "exemplo de código",
				Timings: &RespostaLlamaTimings{
					PromptPerSecond:    85.5,
					PredictedPerSecond: 22.3,
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			http.NotFound(w, r)
		}
	})

	client := &http.Client{
		Transport: &mockTransport{handler: handler},
	}

	opts := OpcoesCalibracao{
		URLLocal:      "http://llama.local",
		TamanhoPrompt: 100,
		TokensSaida:   32,
		HTTPClient:    client,
	}

	res, err := CalibrarLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("esperava sucesso na calibração local, obteve erro: %v", err)
	}

	if res.PromptTokensSec != 85.5 {
		t.Errorf("PromptTokensSec esperado 85.5, obteve %f", res.PromptTokensSec)
	}
	if res.GenTokensSec != 22.3 {
		t.Errorf("GenTokensSec esperado 22.3, obteve %f", res.GenTokensSec)
	}
}

func TestCalibrarLocalForaDoAr(t *testing.T) {
	// Cliente sem transporte ou apontando para endpoint indisponível
	opts := OpcoesCalibracao{
		URLLocal: "http://127.0.0.1:59999",
		HTTPClient: &http.Client{
			Timeout: 50 * time.Millisecond,
		},
	}

	_, err := CalibrarLocal(context.Background(), opts)
	if err == nil {
		t.Fatal("esperava erro para llama-server fora do ar, obteve nil")
	}

	if !strings.Contains(err.Error(), "llama-server fora do ar") {
		t.Errorf("esperava mensagem útil de 'llama-server fora do ar', obteve: %v", err)
	}
}

func TestCalibrarGroqSucessoComTemposInternos(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "gsk_teste_mock_key_12345")

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer gsk_") {
			http.Error(w, "não autorizado", http.StatusUnauthorized)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		// Adiciona cabeçalhos de rate limit da Groq conforme docs/groq.md
		w.Header().Set("x-ratelimit-limit-requests", "30")
		w.Header().Set("x-ratelimit-remaining-requests", "29")
		w.Header().Set("x-ratelimit-remaining-tokens", "5850")
		w.Header().Set("x-ratelimit-reset-tokens", "1.5s")

		w.WriteHeader(http.StatusOK)
		resp := RespostaGroqChat{
			ID: "chatcmpl-mock",
			Usage: RespostaGroqUsage{
				PromptTokens:     100,
				CompletionTokens: 50,
				TotalTokens:      150,
				PromptTime:       0.1,  // 100 tokens em 0.1s = 1000 tok/s
				CompletionTime:   0.25, // 50 tokens em 0.25s = 200 tok/s
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	client := &http.Client{
		Transport: &mockTransport{handler: handler},
	}

	opts := OpcoesCalibracao{
		URLGroq:       "http://groq.mock/v1/chat/completions",
		ModeloGroq:    "llama-3.1-8b-instant",
		TamanhoPrompt: 100,
		TokensSaida:   50,
		HTTPClient:    client,
	}

	res, err := CalibrarGroq(context.Background(), opts)
	if err != nil {
		t.Fatalf("esperava sucesso na calibração Groq, obteve erro: %v", err)
	}

	if res.PromptTokensSec != 1000.0 {
		t.Errorf("PromptTokensSec esperado 1000.0, obteve %f", res.PromptTokensSec)
	}
	if res.GenTokensSec != 200.0 {
		t.Errorf("GenTokensSec esperado 200.0, obteve %f", res.GenTokensSec)
	}

	if res.RateLimit == nil {
		t.Fatal("esperava que cabeçalhos de rate limit tivessem sido capturados")
	}
	if res.RateLimit.RemainingTokens != "5850" {
		t.Errorf("RemainingTokens esperado 5850, obteve %s", res.RateLimit.RemainingTokens)
	}
}

func TestCalibrarGroqSemTemposInternos(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "gsk_teste_mock_key_12345")

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Adiciona cabeçalhos de rate limit da Groq conforme docs/groq.md
		w.Header().Set("x-ratelimit-limit-requests", "30")
		w.Header().Set("x-ratelimit-remaining-requests", "29")
		w.Header().Set("x-ratelimit-remaining-tokens", "5850")
		w.Header().Set("x-ratelimit-reset-tokens", "1.5s")

		w.WriteHeader(http.StatusOK)
		// Simula caso em que a Groq NÃO traz os tempos internos
		resp := RespostaGroqChat{
			ID: "chatcmpl-sem-tempos",
			Usage: RespostaGroqUsage{
				PromptTokens:     100,
				CompletionTokens: 50,
				TotalTokens:      150,
				// Tempos zerados / ausentes
				PromptTime:     0.0,
				CompletionTime: 0.0,
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	client := &http.Client{
		Transport: &mockTransport{handler: handler},
	}

	opts := OpcoesCalibracao{
		URLGroq:       "http://groq.mock/v1/chat/completions",
		ModeloGroq:    "llama-3.1-8b-instant",
		TamanhoPrompt: 100,
		TokensSaida:   50,
		HTTPClient:    client,
	}

	res, err := CalibrarGroq(context.Background(), opts)
	if err != nil {
		t.Fatalf("esperava sucesso com medição wall-clock alternativa, obteve: %v", err)
	}

	if res.PromptTokensSec <= 0 || res.GenTokensSec <= 0 {
		t.Errorf("esperava taxas calculadas positivas, obteve prompt=%f gen=%f", res.PromptTokensSec, res.GenTokensSec)
	}
}

func TestCalibrarGroqChaveAusente(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "")

	opts := OpcoesCalibracao{
		URLGroq: "http://groq.mock/v1/chat/completions",
	}

	_, err := CalibrarGroq(context.Background(), opts)
	if err == nil {
		t.Fatal("esperava erro de chave ausente, obteve nil")
	}

	if !strings.Contains(err.Error(), "chave da API do Groq ausente") {
		t.Errorf("esperava mensagem sobre chave ausente, obteve: %v", err)
	}
}

func TestExecutarCalibracaoCompleta(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)
	t.Setenv("GROQ_API_KEY", "gsk_fake_key_12345")

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "health"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case strings.Contains(r.URL.Path, "completion") && !strings.Contains(r.URL.Path, "chat"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(RespostaLlamaCompletion{
				Content: "ok",
				Timings: &RespostaLlamaTimings{
					PromptPerSecond:    50.0,
					PredictedPerSecond: 15.0,
				},
			})
		default:
			// Endpoint Groq
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(RespostaGroqChat{
				ID: "chatcmpl-ok",
				Usage: RespostaGroqUsage{
					PromptTokens:     80,
					CompletionTokens: 40,
					TotalTokens:      120,
					PromptTime:       0.1,
					CompletionTime:   0.2,
				},
			})
		}
	})

	client := &http.Client{
		Transport: &mockTransport{handler: handler},
	}

	opts := OpcoesCalibracao{
		URLLocal:    "http://mock.llama",
		URLGroq:     "http://mock.groq/chat/completions",
		ModeloLocal: "qwen2.5-coder-7b",
		ModeloGroq:  "llama-3.1-8b-instant",
		HTTPClient:  client,
	}

	p, err := ExecutarCalibracao(context.Background(), opts)
	if err != nil {
		t.Fatalf("falha ao executar calibração completa: %v", err)
	}

	if p.LocalPromptTokensSec != 50.0 {
		t.Errorf("esperava 50.0 tok/s no LocalPrompt, obteve %f", p.LocalPromptTokensSec)
	}
	if p.GroqPromptTokensSec != 800.0 {
		t.Errorf("esperava 800.0 tok/s no GroqPrompt, obteve %f", p.GroqPromptTokensSec)
	}

	// Verifica se foi salvo no perfil.json
	carregado, err := perfil.Carregar()
	if err != nil {
		t.Fatalf("falha ao carregar perfil salvo após calibração: %v", err)
	}
	if carregado.ModeloLocal != "qwen2.5-coder-7b" {
		t.Errorf("esperava modelo salvo qwen2.5-coder-7b, obteve %s", carregado.ModeloLocal)
	}
}

func TestExecutarCalibracaoMultiplosTamanhos(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)
	t.Setenv("GROQ_API_KEY", "gsk_fake_key_12345")

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "health"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case strings.Contains(r.URL.Path, "completion") && !strings.Contains(r.URL.Path, "chat"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(RespostaLlamaCompletion{
				Content: "ok",
				Timings: &RespostaLlamaTimings{
					PromptPerSecond:    45.0,
					PredictedPerSecond: 12.0,
				},
			})
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(RespostaGroqChat{
				ID: "chatcmpl-ok",
				Usage: RespostaGroqUsage{
					PromptTokens:     100,
					CompletionTokens: 50,
					TotalTokens:      150,
					PromptTime:       0.1,
					CompletionTime:   0.25,
				},
			})
		}
	})

	client := &http.Client{
		Transport: &mockTransport{handler: handler},
	}

	opts := OpcoesCalibracao{
		URLLocal:    "http://mock.llama",
		URLGroq:     "http://mock.groq/chat/completions",
		ModeloLocal: "qwen2.5-coder-7b",
		ModeloGroq:  "llama-3.1-8b-instant",
		Tamanhos:    []int{1000, 4000, 8000},
		HTTPClient:  client,
	}

	p, err := ExecutarCalibracao(context.Background(), opts)
	if err != nil {
		t.Fatalf("falha ao executar calibração multi-tamanhos: %v", err)
	}

	if len(p.Pontos) != 3 {
		t.Fatalf("esperava 3 pontos calibrados, obteve %d", len(p.Pontos))
	}

	if p.Pontos[0].TamanhoContexto != 1000 || p.Pontos[1].TamanhoContexto != 4000 || p.Pontos[2].TamanhoContexto != 8000 {
		t.Errorf("tamanhos de contexto inesperados nos pontos: %+v", p.Pontos)
	}
}
