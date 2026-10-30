package estimar

import (
	"testing"
	"time"

	"ssdai/internal/perfil"
)

func TestTempoTotal(t *testing.T) {
	// 1000 tokens de prompt a 100 tok/s = 10s
	// 500 tokens de saída a 25 tok/s = 20s
	// Total 1 rodada = 30s
	dur := TempoTotal(1000, 500, 100.0, 25.0)
	esperado := 30 * time.Second
	if dur != esperado {
		t.Errorf("esperava %v, obteve %v", esperado, dur)
	}

	// Com 3 rodadas = 90s
	dur3 := TempoTotal(1000, 500, 100.0, 25.0, 3)
	esperado3 := 90 * time.Second
	if dur3 != esperado3 {
		t.Errorf("esperava %v com 3 rodadas, obteve %v", esperado3, dur3)
	}

	// Tratamento com velocidade zero ou negativa
	if z := TempoTotal(1000, 500, 0, 25.0); z != 0 {
		t.Errorf("esperava 0 para velocidade zero, obteve %v", z)
	}
}

func TestFormatar(t *testing.T) {
	testes := []struct {
		d        time.Duration
		esperado string
	}{
		{0, "0s"},
		{-5 * time.Second, "0s"},
		{450 * time.Millisecond, "450ms"},
		{5 * time.Second, "5.0s"},
		{12500 * time.Millisecond, "12.5s"},
		{90 * time.Second, "1m 30s"},
		{3665 * time.Second, "1h 01m 05s"},
	}

	for _, tt := range testes {
		resultado := Formatar(tt.d)
		if resultado != tt.esperado {
			t.Errorf("para %v esperava %q, obteve %q", tt.d, tt.esperado, resultado)
		}
	}
}

func TestComparar(t *testing.T) {
	p := &perfil.Perfil{
		LocalPromptTokensSec: 50.0,
		LocalGenTokensSec:    10.0,
		GroqPromptTokensSec:  500.0,
		GroqGenTokensSec:     100.0,
	}

	res, err := Comparar(p, 500, 100)
	if err != nil {
		t.Fatalf("erro inesperado ao comparar: %v", err)
	}

	// Local: 500/50 + 100/10 = 10s + 10s = 20s
	// Groq: 500/500 + 100/100 = 1s + 1s = 2s
	if res.TempoLocal != 20*time.Second {
		t.Errorf("TempoLocal esperado 20s, obteve %v", res.TempoLocal)
	}
	if res.TempoGroq != 2*time.Second {
		t.Errorf("TempoGroq esperado 2s, obteve %v", res.TempoGroq)
	}
	if res.MaisRapido != "GROQ" {
		t.Errorf("esperava Groq mais rápido, obteve %s", res.MaisRapido)
	}
	if res.DiferencaVezes != 10.0 {
		t.Errorf("esperava diferença de 10x, obteve %.1fx", res.DiferencaVezes)
	}
}

func TestCompararComMultiplosPontosInterpolados(t *testing.T) {
	// Perfil com 2 pontos medidos
	p := &perfil.Perfil{
		Pontos: []perfil.PontoCalibracao{
			{
				TamanhoContexto:      1000,
				LocalPromptTokensSec: 100.0,
				LocalGenTokensSec:    20.0,
				GroqPromptTokensSec:  1000.0,
				GroqGenTokensSec:     200.0,
			},
			{
				TamanhoContexto:      3000,
				LocalPromptTokensSec: 20.0,
				LocalGenTokensSec:    10.0,
				GroqPromptTokensSec:  1000.0,
				GroqGenTokensSec:     200.0,
			},
		},
	}

	// Consulta em 2000 tokens (ponto médio: LocalPrompt=60 tok/s, LocalGen=15 tok/s)
	// Com saída de 150 tokens:
	// Tempo Local = 2000/60 + 150/15 = 33.333s + 10s = 43.333s
	res, err := Comparar(p, 2000, 150)
	if err != nil {
		t.Fatalf("erro ao estimar com múltiplos pontos: %v", err)
	}

	if !res.Interpolado {
		t.Error("esperava campo Interpolado=true")
	}

	if res.Velocidades.LocalPromptTokensSec != 60.0 {
		t.Errorf("esperava velocidade interpolada 60.0 tok/s, obteve %f", res.Velocidades.LocalPromptTokensSec)
	}
	if res.Velocidades.LocalGenTokensSec != 15.0 {
		t.Errorf("esperava velocidade interpolada 15.0 tok/s, obteve %f", res.Velocidades.LocalGenTokensSec)
	}
}

func TestCompararComEstouroDeRateLimit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	// Salva limites onde o modelo tem cota de 3000 tokens/min
	limites := &perfil.Limites{
		Modelos: map[string]perfil.LimiteModelo{
			"llama-3.1-8b-instant": {
				TokensPorMinuto: 3000,
			},
		},
	}
	if err := perfil.SalvarLimites(limites); err != nil {
		t.Fatalf("falha ao salvar limites: %v", err)
	}

	p := &perfil.Perfil{
		ModeloLocal:          "local-test",
		ModeloGroq:           "llama-3.1-8b-instant",
		LocalPromptTokensSec: 50.0,
		LocalGenTokensSec:    10.0,
		GroqPromptTokensSec:  1000.0,
		GroqGenTokensSec:     200.0,
	}

	// Cenário 1: 2000 prompt + 500 saída = 2500 tokens (dentro do limite de 3000)
	resOk, err := Comparar(p, 2000, 500)
	if err != nil {
		t.Fatalf("erro ao estimar dentro do limite: %v", err)
	}
	if resOk.AvisoLimite != nil {
		t.Errorf("não esperava aviso de limite para 2500 tokens")
	}
	if resOk.TempoGroqTotal != resOk.TempoGroq {
		t.Errorf("TempoGroqTotal deveria ser igual a TempoGroq")
	}

	// Cenário 2: 4000 prompt + 500 saída = 4500 tokens (estoura 3000 em 1500 tokens) -> 1 janela de espera (+1 minuto)
	resEstouro, err := Comparar(p, 4000, 500)
	if err != nil {
		t.Fatalf("erro ao estimar com estouro de limite: %v", err)
	}
	if resEstouro.AvisoLimite == nil {
		t.Fatal("esperava aviso de limite para 4500 tokens")
	}
	if resEstouro.AvisoLimite.TempoEspera != time.Minute {
		t.Errorf("esperava 1 minuto de espera, obteve %v", resEstouro.AvisoLimite.TempoEspera)
	}
	if resEstouro.TempoGroqTotal != resEstouro.TempoGroq+time.Minute {
		t.Errorf("TempoGroqTotal esperado %v, obteve %v", resEstouro.TempoGroq+time.Minute, resEstouro.TempoGroqTotal)
	}
}

func TestCompararComAjusteHistorico(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	// Registra 3 tarefas de 'refatoracao' com média de saída de 600 tokens e 3 rodadas
	for i := 0; i < 3; i++ {
		r := &perfil.RegistroTarefa{
			Tipo:          "refatoracao",
			Modo:          "LOCAL",
			PromptTokens:  1500,
			GenTokens:     600,
			Rodadas:       3,
			TempoEstimado: 40 * time.Second,
			TempoReal:     45 * time.Second,
		}
		if err := perfil.RegistrarTarefa(r); err != nil {
			t.Fatalf("falha ao registrar tarefa de teste: %v", err)
		}
	}

	p := &perfil.Perfil{
		ModeloLocal:          "local-test",
		ModeloGroq:           "groq-test",
		LocalPromptTokensSec: 100.0,
		LocalGenTokensSec:    20.0,
		GroqPromptTokensSec:  1000.0,
		GroqGenTokensSec:     200.0,
	}

	// Faz estimativa passando saída padrão de 200 e rodadas=1, mas informando tipo 'refatoracao'
	opts := OpcoesEstimativa{
		PromptTokens: 1000,
		GenTokens:    200,
		Rodadas:      1,
		TipoTarefa:   "refatoracao",
	}

	res, err := CompararComOpcoes(p, opts)
	if err != nil {
		t.Fatalf("erro ao estimar com opções: %v", err)
	}

	if res.HistoricoInfo == nil {
		t.Fatal("esperava HistoricoInfo não nulo")
	}
	if !res.HistoricoInfo.AjustadoPeloHistorico {
		t.Error("esperava AjustadoPeloHistorico=true para 3 registros")
	}

	// A saída e as rodadas devem ter sido ajustadas pela média histórica real (600 saída, 3 rodadas)
	if res.GenTokens != 600 {
		t.Errorf("GenTokens ajustado esperado 600, obteve %d", res.GenTokens)
	}
	if res.Rodadas != 3 {
		t.Errorf("Rodadas ajustadas esperado 3, obteve %d", res.Rodadas)
	}
}
