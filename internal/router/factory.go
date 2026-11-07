package router

import (
	"fmt"
	"strings"
)

// ConfigRouter agrega configurações opcionais para instanciar qualquer uma das 4 condições experimentais.
type ConfigRouter struct {
	Heuristica OpcoesHeuristicas
	ICL        OpcoesICL
}

// NovoRouter instancia a implementação de Router correspondente à condição experimental:
//   - "local":      Condição 1 (Local Exclusivo)
//   - "nuvem":      Condição 2 (Nuvem Exclusiva)
//   - "heuristico": Condição 3 (Regras Heurísticas Predefinidas)
//   - "icl":        Condição 4 (Roteamento Orientado por In-Context Learning)
func NovoRouter(politica string, cfg ConfigRouter) (Router, error) {
	switch strings.ToLower(strings.TrimSpace(politica)) {
	case PoliticaLocalExclusivo, "1", "local_exclusivo":
		return NovoRoteadorLocalExclusivo(), nil
	case PoliticaNuvemExclusiva, "2", "groq", "nuvem_exclusiva":
		return NovoRoteadorNuvemExclusiva(), nil
	case PoliticaHeuristica, "3", "regras", "heuristica":
		return NovoRoteadorHeuristico(cfg.Heuristica), nil
	case PoliticaICL, "4", "in-context", "in_context_learning":
		return NovoRoteadorICL(cfg.ICL), nil
	default:
		return nil, fmt.Errorf("política de roteamento desconhecida %q (valores aceitos: local, nuvem, heuristico, icl)", politica)
	}
}
