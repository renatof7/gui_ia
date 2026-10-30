package perfil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSalvarECarregarPerfil(t *testing.T) {
	// Usa pasta temporária isolada para o teste
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	pOriginal := NovoPerfil("local-test-model", "groq-test-model")
	pOriginal.LocalPromptTokensSec = 45.5
	pOriginal.LocalGenTokensSec = 12.3
	pOriginal.GroqPromptTokensSec = 850.0
	pOriginal.GroqGenTokensSec = 140.0

	if err := Salvar(pOriginal); err != nil {
		t.Fatalf("esperava sucesso ao salvar perfil, obteve erro: %v", err)
	}

	carregado, err := Carregar()
	if err != nil {
		t.Fatalf("esperava sucesso ao carregar perfil, obteve erro: %v", err)
	}

	if carregado.ModeloLocal != pOriginal.ModeloLocal {
		t.Errorf("ModeloLocal esperado %s, obteve %s", pOriginal.ModeloLocal, carregado.ModeloLocal)
	}
	if carregado.ModeloGroq != pOriginal.ModeloGroq {
		t.Errorf("ModeloGroq esperado %s, obteve %s", pOriginal.ModeloGroq, carregado.ModeloGroq)
	}
	if carregado.LocalGenTokensSec != pOriginal.LocalGenTokensSec {
		t.Errorf("LocalGenTokensSec esperado %f, obteve %f", pOriginal.LocalGenTokensSec, carregado.LocalGenTokensSec)
	}
}

func TestCarregarPerfilInexistente(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	_, err := Carregar()
	if err == nil {
		t.Fatal("esperava erro ao tentar carregar perfil inexistente, mas retornou nil")
	}
}

func TestCarregarPerfilCorrompido(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	configDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("falha ao criar pasta config: %v", err)
	}

	caminho := filepath.Join(configDir, "perfil.json")

	// Caso 1: Arquivo vazio
	if err := os.WriteFile(caminho, []byte(""), 0644); err != nil {
		t.Fatalf("falha ao criar perfil vazio: %v", err)
	}
	_, err := Carregar()
	if err == nil || !errors.Is(err, ErroPerfilCorrompido) {
		t.Fatalf("esperava ErroPerfilCorrompido para arquivo vazio, obteve: %v", err)
	}

	// Caso 2: JSON truncado / inválido
	if err := os.WriteFile(caminho, []byte("{ \"modelo_local\": \"teste\", "), 0644); err != nil {
		t.Fatalf("falha ao escrever JSON corrompido: %v", err)
	}
	_, err = Carregar()
	if err == nil || !errors.Is(err, ErroPerfilCorrompido) {
		t.Fatalf("esperava ErroPerfilCorrompido para JSON corrompido, obteve: %v", err)
	}

	// Caso 3: JSON com dados zerados/inválidos
	if err := os.WriteFile(caminho, []byte(`{"modelo_local":"teste","local_gen_tokens_sec":0}`), 0644); err != nil {
		t.Fatalf("falha ao escrever JSON inválido: %v", err)
	}
	_, err = Carregar()
	if err == nil || !errors.Is(err, ErroPerfilCorrompido) {
		t.Fatalf("esperava ErroPerfilCorrompido para métricas zeradas, obteve: %v", err)
	}
}

func TestRaizPersonalizada(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	raiz := Raiz()
	if raiz != filepath.Clean(dir) {
		t.Errorf("esperava raiz %s, obteve %s", dir, raiz)
	}
}

func TestInterpolacaoPontos(t *testing.T) {
	// Perfil com 3 pontos medidos: 1000, 4000, 8000
	p := &Perfil{
		Pontos: []PontoCalibracao{
			{
				TamanhoContexto:      1000,
				LocalPromptTokensSec: 100.0,
				LocalGenTokensSec:    20.0,
				GroqPromptTokensSec:  1000.0,
				GroqGenTokensSec:     200.0,
			},
			{
				TamanhoContexto:      4000,
				LocalPromptTokensSec: 40.0,
				LocalGenTokensSec:    14.0,
				GroqPromptTokensSec:  950.0,
				GroqGenTokensSec:     190.0,
			},
			{
				TamanhoContexto:      8000,
				LocalPromptTokensSec: 20.0,
				LocalGenTokensSec:    10.0,
				GroqPromptTokensSec:  900.0,
				GroqGenTokensSec:     180.0,
			},
		},
	}

	// 1. Abaixo do limite mínimo (< 1000) usa o valor do ponto de 1000
	ptAbaixo := p.Interpolar(500)
	if ptAbaixo.LocalPromptTokensSec != 100.0 {
		t.Errorf("esperava 100.0 para contexto 500, obteve %f", ptAbaixo.LocalPromptTokensSec)
	}

	// 2. Acima do limite máximo (> 8000) usa o valor do ponto de 8000
	ptAcima := p.Interpolar(10000)
	if ptAcima.LocalPromptTokensSec != 20.0 {
		t.Errorf("esperava 20.0 para contexto 10000, obteve %f", ptAcima.LocalPromptTokensSec)
	}

	// 3. Exatamente em um ponto calibrado (4000)
	ptExato := p.Interpolar(4000)
	if ptExato.LocalPromptTokensSec != 40.0 || ptExato.LocalGenTokensSec != 14.0 {
		t.Errorf("esperava valores exatos no ponto 4000, obteve prompt=%f gen=%f", ptExato.LocalPromptTokensSec, ptExato.LocalGenTokensSec)
	}

	// 4. Ponto médio entre 1000 e 4000 -> 2500 tokens (t = 0.5)
	// LocalPrompt esperado: 100 + 0.5 * (40 - 100) = 70.0
	// LocalGen esperado: 20 + 0.5 * (14 - 20) = 17.0
	ptMeio := p.Interpolar(2500)
	if ptMeio.LocalPromptTokensSec != 70.0 {
		t.Errorf("esperava 70.0 para LocalPrompt no contexto 2500, obteve %f", ptMeio.LocalPromptTokensSec)
	}
	if ptMeio.LocalGenTokensSec != 17.0 {
		t.Errorf("esperava 17.0 para LocalGen no contexto 2500, obteve %f", ptMeio.LocalGenTokensSec)
	}
}

func TestCompatibilidadePerfilAntigoSemPontos(t *testing.T) {
	// Perfil legado contendo apenas métricas únicas (sem slice Pontos)
	pLegado := &Perfil{
		ModeloLocal:          "modelo-antigo",
		LocalPromptTokensSec: 55.0,
		LocalGenTokensSec:    15.0,
		GroqPromptTokensSec:  800.0,
		GroqGenTokensSec:     120.0,
	}

	// Deve funcionar e retornar as métricas fixas independente do tamanho pedido
	pt := pLegado.Interpolar(5000)
	if pt.LocalPromptTokensSec != 55.0 {
		t.Errorf("esperava 55.0 para perfil legado, obteve %f", pt.LocalPromptTokensSec)
	}
	if pt.LocalGenTokensSec != 15.0 {
		t.Errorf("esperava 15.0 para perfil legado, obteve %f", pt.LocalGenTokensSec)
	}
}

func TestSalvarECarregarLimites(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	// Sem arquivo salvo deve retornar nil sem erro
	limitesVazio, err := CarregarLimites()
	if err != nil {
		t.Fatalf("erro inesperado ao carregar limites inexistentes: %v", err)
	}
	if limitesVazio != nil {
		t.Errorf("esperava nil para arquivo de limites inexistente, obteve %+v", limitesVazio)
	}

	// Salva limites
	l := &Limites{
		Modelos: map[string]LimiteModelo{
			"llama-3.1-8b-instant": {
				RequisicoesPorMinuto: 30,
				TokensPorMinuto:      6000,
				RequisicoesPorDia:    14400,
			},
		},
	}

	if err := SalvarLimites(l); err != nil {
		t.Fatalf("falha ao salvar limites: %v", err)
	}

	carregado, err := CarregarLimites()
	if err != nil {
		t.Fatalf("falha ao carregar limites salvos: %v", err)
	}

	mod, ok := carregado.ObterLimiteModelo("LLAMA-3.1-8B-INSTANT")
	if !ok {
		t.Fatal("esperava encontrar modelo com case-insensitive")
	}
	if mod.TokensPorMinuto != 6000 {
		t.Errorf("TokensPorMinuto esperado 6000, obteve %d", mod.TokensPorMinuto)
	}
}

func TestCarregarLimitesCorrompidos(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	caminho := filepath.Join(dir, "config", "limites.json")
	_ = os.MkdirAll(filepath.Dir(caminho), 0755)

	// Arquivo vazio
	_ = os.WriteFile(caminho, []byte(""), 0644)
	_, err := CarregarLimites()
	if err == nil || !errors.Is(err, ErroLimitesCorrompido) {
		t.Fatalf("esperava ErroLimitesCorrompido para limites vazio, obteve: %v", err)
	}

	// JSON truncado
	_ = os.WriteFile(caminho, []byte("{ \"modelos\": "), 0644)
	_, err = CarregarLimites()
	if err == nil || !errors.Is(err, ErroLimitesCorrompido) {
		t.Fatalf("esperava ErroLimitesCorrompido para JSON corrompido, obteve: %v", err)
	}
}

func TestRegistrarECarregarHistorico(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	// Sem histórico deve retornar slice vazio
	regs, err := CarregarHistorico()
	if err != nil {
		t.Fatalf("erro inesperado ao ler histórico vazio: %v", err)
	}
	if len(regs) != 0 {
		t.Fatalf("esperava 0 registros, obteve %d", len(regs))
	}

	// Adiciona primeiro registro
	r1 := &RegistroTarefa{
		Tipo:          "bugfix",
		Modo:          "LOCAL",
		PromptTokens:  1000,
		GenTokens:     200,
		Rodadas:       1,
		TempoEstimado: 20 * time.Second,
		TempoReal:     25 * time.Second,
	}
	if err := RegistrarTarefa(r1); err != nil {
		t.Fatalf("falha ao registrar primeira tarefa: %v", err)
	}

	// Adiciona segundo registro
	r2 := &RegistroTarefa{
		Tipo:          "bugfix",
		Modo:          "LOCAL",
		PromptTokens:  1200,
		GenTokens:     400,
		Rodadas:       2,
		TempoEstimado: 30 * time.Second,
		TempoReal:     33 * time.Second,
	}
	if err := RegistrarTarefa(r2); err != nil {
		t.Fatalf("falha ao registrar segunda tarefa: %v", err)
	}

	// Adiciona terceiro registro
	r3 := &RegistroTarefa{
		Tipo:          "bugfix",
		Modo:          "GROQ",
		PromptTokens:  1000,
		GenTokens:     300,
		Rodadas:       1,
		TempoEstimado: 3 * time.Second,
		TempoReal:     3 * time.Second,
	}
	if err := RegistrarTarefa(r3); err != nil {
		t.Fatalf("falha ao registrar terceira tarefa: %v", err)
	}

	regsCarregados, err := CarregarHistorico()
	if err != nil {
		t.Fatalf("erro ao carregar histórico: %v", err)
	}
	if len(regsCarregados) != 3 {
		t.Fatalf("esperava 3 registros, obteve %d", len(regsCarregados))
	}

	// Valida cálculo do ajuste com 3 registros do tipo 'bugfix'
	ajuste, err := ObterAjusteHistorico("bugfix")
	if err != nil {
		t.Fatalf("falha ao obter ajuste de histórico: %v", err)
	}
	if ajuste == nil {
		t.Fatal("esperava ajuste não nulo para bugfix")
	}
	if ajuste.TotalRegistros != 3 {
		t.Errorf("TotalRegistros esperado 3, obteve %d", ajuste.TotalRegistros)
	}
	// Médias: GenTokens=(200+400+300)/3 = 300, Rodadas=(1+2+1)/3 = 1
	if ajuste.MediaGenTokens != 300 {
		t.Errorf("MediaGenTokens esperada 300, obteve %d", ajuste.MediaGenTokens)
	}
	if ajuste.MediaRodadas != 1 {
		t.Errorf("MediaRodadas esperada 1, obteve %d", ajuste.MediaRodadas)
	}
}
