package iniciar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestVerificarHealthMockDirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer server.Close()

	// Testa host mock inalcançável
	ok := VerificarHealthLlamaServer(server.Client(), "host-inexistente", 8080)
	if ok {
		t.Error("esperava false para host mock inalcançável")
	}
}

func TestIniciarOpenCodeChaveAusente(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)
	t.Setenv("GROQ_API_KEY", "")

	// Cria binário fake do opencode
	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0755)
	fakeBin := filepath.Join(binDir, "opencode.exe")
	_ = os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0755)

	err := IniciarOpenCode(context.Background(), "GROQ", "llama-3.1-8b-instant")
	if err == nil {
		t.Fatal("esperava erro ao tentar iniciar modo Groq sem chave de API, obteve nil")
	}
}

func TestTestarInternet(t *testing.T) {
	// A função deve executar e retornar um booleano sem gerar pânico
	_ = TestarInternet()
}
