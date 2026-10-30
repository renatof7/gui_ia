package main

import (
	"strings"
	"testing"

	"ssdai/internal/perfil"
)

func TestExecutarAjuda(t *testing.T) {
	if err := executar([]string{}); err != nil {
		t.Errorf("esperava sucesso para comando vazio (ajuda), obteve %v", err)
	}
	if err := executar([]string{"ajuda"}); err != nil {
		t.Errorf("esperava sucesso para comando ajuda, obteve %v", err)
	}
	if err := executar([]string{"--debug", "ajuda"}); err != nil {
		t.Errorf("esperava sucesso com flag --debug global, obteve %v", err)
	}
}

func TestExecutarComandoDesconhecido(t *testing.T) {
	err := executar([]string{"comando_inexistente"})
	if err == nil {
		t.Fatal("esperava erro para comando desconhecido, obteve nil")
	}
	if !strings.Contains(err.Error(), "comando desconhecido") {
		t.Errorf("mensagem de erro inesperada: %v", err)
	}
}

func TestExecutarEstimarComPerfil(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSDAI_RAIZ", dir)

	// Sem perfil salvo primeiro
	errSemPerfil := executar([]string{"estimar"})
	if errSemPerfil == nil {
		t.Fatal("esperava erro ao estimar sem perfil, obteve nil")
	}

	// Salva um perfil de teste
	p := perfil.NovoPerfil("modelo-local", "modelo-groq")
	p.LocalPromptTokensSec = 60.0
	p.LocalGenTokensSec = 15.0
	p.GroqPromptTokensSec = 600.0
	p.GroqGenTokensSec = 150.0
	if err := perfil.Salvar(p); err != nil {
		t.Fatalf("falha ao salvar perfil de teste: %v", err)
	}

	// Executa estimativa com sucesso
	if err := executar([]string{"estimar", "--prompt", "1200", "--saida", "300", "--rodadas", "2"}); err != nil {
		t.Fatalf("esperava sucesso ao estimar com perfil válido, obteve: %v", err)
	}

	// Executa com flag --debug
	if err := executar([]string{"--debug", "estimar", "--prompt", "500"}); err != nil {
		t.Fatalf("esperava sucesso com flag --debug, obteve: %v", err)
	}

	// Testa calibração com validação de tamanhos inválidos
	errTamanhos := executar([]string{"calibrar", "--tamanhos", "1000,invalido"})
	if errTamanhos == nil {
		t.Fatal("esperava erro ao passar tamanho de contexto inválido, obteve nil")
	}

	// Testa iniciar com modo groq sem chave
	t.Setenv("GROQ_API_KEY", "")
	errIniciarSemChave := executar([]string{"iniciar", "--modo", "groq"})
	if errIniciarSemChave == nil {
		t.Fatal("esperava erro ao tentar iniciar modo groq sem chave, obteve nil")
	}

	// Testa registrar tarefa no histórico
	errReg := executar([]string{"registrar", "--tipo", "bugfix", "--modo", "local", "--tempo", "30s"})
	if errReg != nil {
		t.Fatalf("esperava sucesso ao registrar tarefa, obteve: %v", errReg)
	}
}
