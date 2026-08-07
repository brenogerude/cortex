// internal/types/modules.go
package types

// DatasetMeta is the version of one stored state file of a module.
type DatasetMeta struct {
	Name         string `json:"name"`
	Version      int64  `json:"version"`
	LastModified string `json:"lastModified"`
}

// ModuleMeta is a module's state version: the sum of its datasets' versions
// (it only grows) and the latest of their change times. The UI refetches a
// page's data when its module's version changes.
type ModuleMeta struct {
	Name         string        `json:"name"`
	Version      int64         `json:"version"`
	LastModified string        `json:"lastModified"`
	Datasets     []DatasetMeta `json:"datasets"`
}

// ModulesData is the "modules" SSE event.
type ModulesData struct {
	Modules []ModuleMeta `json:"modules"`
}
