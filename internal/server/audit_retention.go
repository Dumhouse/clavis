package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dumhouse/clavis/internal/audit"
)

func (s *Server) auditCheckpointRetention() func(*audit.Checkpoint) error {
	dir := s.cfg.Audit.CheckpointDir
	if dir == "" {
		return nil
	}
	return func(cp *audit.Checkpoint) error {
		payload, err := json.Marshal(checkpointBodyFrom(cp))
		if err != nil {
			return err
		}
		// Different signatures (including after a root-key rotation) get separate files.
		name := filepath.Join(dir, fmt.Sprintf("checkpoint-%x.json", sha256.Sum256(payload)))
		if _, err := os.Stat(name); err == nil {
			return nil
		}
		// Require the operator's destination to exist, so a missing mount fails visibly.
		temp, err := os.CreateTemp(dir, ".clavis-checkpoint-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(temp.Name()); _ = temp.Close() }()
		if _, err := temp.Write(payload); err != nil {
			return err
		}
		if err := temp.Sync(); err != nil {
			return err
		}
		if err := temp.Close(); err != nil {
			return err
		}
		return os.Rename(temp.Name(), name)
	}
}
