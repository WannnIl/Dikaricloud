package nodes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"dikaricloud/backend/internal/storage"
)

type TransferOptions struct {
	ConflictPolicy string             `json:"conflictPolicy"`
	Replacements   []TransferConflict `json:"replacements"`
}

type TransferConflict struct {
	SourceID     string `json:"sourceId"`
	TargetID     string `json:"targetId"`
	Name         string `json:"name"`
	Revision     string `json:"revision"`
	CanOverwrite bool   `json:"canOverwrite"`
}

type TransferConflicts []TransferConflict

func (TransferConflicts) Error() string { return ErrNameConflict.Error() }

func transferOptions(options []TransferOptions) TransferOptions {
	if len(options) == 0 {
		return TransferOptions{}
	}
	return options[0]
}

func (s *Service) planTransfer(ctx context.Context, userID string, sources []Node, parentID *string, moving bool, options TransferOptions) (map[string]Node, error) {
	switch options.ConflictPolicy {
	case "", "rename":
		return nil, nil
	case "ask", "overwrite":
	default:
		return nil, fmt.Errorf("%w: pilihan benturan nama tidak valid", ErrNameConflict)
	}

	approved := make(map[string]TransferConflict, len(options.Replacements))
	for _, target := range options.Replacements {
		approved[target.SourceID] = target
	}
	sourceIDs := make(map[string]bool, len(sources))
	for _, source := range sources {
		sourceIDs[source.ID] = true
	}
	replacements := make(map[string]Node)
	seenTargets := make(map[string]bool)
	var conflicts TransferConflicts
	canProceed := options.ConflictPolicy == "overwrite"
	for _, source := range sources {
		if moving && sameParent(source.ParentID, parentID) {
			continue
		}
		var target Node
		err := s.db.QueryRowContext(ctx, `
			SELECT id, name, type, rel_path, sha256, updated_at FROM nodes
			WHERE user_id=? AND COALESCE(parent_id,'ROOT')=COALESCE(?,'ROOT')
				AND name=? COLLATE NOCASE AND is_trashed=0
		`, userID, parentID, source.Name).Scan(&target.ID, &target.Name, &target.Type, &target.RelPath, &target.SHA256, &target.UpdatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		conflict := TransferConflict{
			SourceID: source.ID, TargetID: target.ID, Name: target.Name,
			Revision:     target.SHA256 + ":" + target.UpdatedAt,
			CanOverwrite: source.Type == "FILE" && target.Type == "FILE" && !sourceIDs[target.ID] && !seenTargets[target.ID],
		}
		conflicts = append(conflicts, conflict)
		seenTargets[target.ID] = true
		expected := approved[source.ID]
		if !conflict.CanOverwrite || expected.TargetID != conflict.TargetID || expected.Revision != conflict.Revision {
			canProceed = false
		}
		replacements[source.ID] = target
	}
	if len(conflicts) > 0 && !canProceed {
		return nil, conflicts
	}
	return replacements, nil
}

func (s *Service) stageTransferReplacement(ctx context.Context, tx *sql.Tx, userID string, target Node, now string) (string, error) {
	trashPath, err := storage.ResolveUserTrash(s.cfg.DataDir, userID, target.ID)
	if err != nil {
		return "", err
	}
	var valid bool
	err = tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM nodes
		WHERE id=? AND user_id=? AND type='FILE' AND is_trashed=0 AND rel_path=? AND sha256=? AND updated_at=?)
	`, target.ID, userID, target.RelPath, target.SHA256, target.UpdatedAt).Scan(&valid)
	if err != nil {
		return "", err
	}
	if !valid {
		return "", ErrNodeChanged
	}
	if err := MarkTrashed(ctx, tx, userID, target.ID, target.RelPath, false, now); err != nil {
		return "", err
	}
	return trashPath, nil
}
