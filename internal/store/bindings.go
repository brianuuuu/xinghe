package store

import (
	"github.com/brianuuuu/xinghe/internal/domain"
	"os"
)

// ResolveProjectWorkdir runs before entering a transaction. Existing alias
// resolution shares the backup path implementation, including Windows handles.
func ResolveProjectWorkdir(path, dataDir string) (string, error) {
	p, err := canonicalBackupPath(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return "", problem(domain.ErrInvalidRequest, "workdir must be an existing directory")
	}
	d, err := canonicalBackupPath(dataDir)
	if err != nil {
		return "", err
	}
	if backupPathsOverlap(p, d) {
		return "", problem(domain.ErrInvalidRequest, "workdir overlaps runtime data directory")
	}
	return p, nil
}
func (r *readRepository) ProjectBinding(id domain.ProjectID) (*domain.ProjectBinding, error) {
	var b domain.ProjectBinding
	err := r.load(projectBindingRecord(&b), id)
	if err != nil {
		return nil, optionalRecord(err)
	}
	return &b, nil
}
func (r *readRepository) ProjectHasOpenRuns(id domain.ProjectID) (bool, error) {
	if !r.active {
		return false, problem(domain.ErrInvalidRequest, "repository expired")
	}
	var found bool
	err := r.q.QueryRowContext(r.ctx, "SELECT EXISTS(SELECT 1 FROM runs JOIN tasks ON tasks.id=runs.task_id WHERE tasks.project_id=? AND runs.state NOT IN ('exited','failed'))", id).Scan(&found)
	return found, readError(err)
}
func (r *repository) requireIdleProject(id domain.ProjectID) error {
	active, err := r.ProjectHasOpenRuns(id)
	if err != nil {
		return err
	}
	if active {
		return problem(domain.ErrInvalidTransition, "project has active or unknown runs")
	}
	return nil
}
