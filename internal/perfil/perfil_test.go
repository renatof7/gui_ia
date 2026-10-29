package perfil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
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
