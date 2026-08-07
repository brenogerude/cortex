// internal/httpapi/modules.go - module state versions: the "modules" SSE
// event, so a page refetches only when its module changed.
package httpapi

import (
	"cortex/api/internal/types"
)

// ModuleLister is the module registry (modules.Registry).
type ModuleLister interface {
	List() types.ModulesData
}

// ModulesEvent is the SSE event carrying every module's version.
const ModulesEvent = "modules"

// WithModules installs the module registry.
func WithModules(m ModuleLister) Option { return func(h *handlers) { h.modules = m } }

func (h *handlers) moduleList() types.ModulesData {
	if h.modules == nil {
		return types.ModulesData{Modules: []types.ModuleMeta{}}
	}
	return h.modules.List()
}
