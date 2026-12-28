package store

import (
	"context"

	"github.com/great-magician-01/foundation/internal/model"
)

func (s *Store) GetEditionSnapshotByGeneration(ctx context.Context, generationID string) (*model.EditionSnapshot, error) {
	v, err := s.GetGeneratedVersion(ctx, generationID)
	if err != nil || v == nil {
		return nil, err
	}
	return s.GetEditionSnapshot(ctx, v.EditionDate)
}
