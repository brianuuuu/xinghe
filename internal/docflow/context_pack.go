package docflow

import (
	"context"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/star"
)

func (s *Service) BuildContextPack(ctx context.Context, input domain.ContextPackInput) (domain.ContextPack, error) {
	if err := ctx.Err(); err != nil {
		return domain.ContextPack{}, err
	}
	return star.BuildContextPack(input)
}
