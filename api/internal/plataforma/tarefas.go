package plataforma

import (
	"context"

	"nitrous/api/internal/platform/jobs"
)

// Programada anota que a rotina foi iniciada neste servidor.
func (s *Service) Programada(context.Context, jobs.Rotina) {}

// Executada anota que a rotina concluiu uma rodada.
func (s *Service) Executada(context.Context, jobs.Rotina) {}
