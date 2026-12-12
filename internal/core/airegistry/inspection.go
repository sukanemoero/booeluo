package airegistry

import "context"

type RevisionPage struct {
	Items []Draft `json:"items"`
	NextBefore int64 `json:"next_before,omitempty"`
}
type DependencyReport struct {
	Kind Kind `json:"kind"`
	ID string `json:"id"`
	HeadRevision int64 `json:"head_revision"`
	Referenced bool `json:"referenced"`
	Registered bool `json:"registered"`
	CredentialConfigured bool `json:"credential_configured"`
	Deletable bool `json:"deletable"`
	References []Dependency `json:"references"`
	Truncated bool `json:"truncated"`
}
type Inspector interface {
	ListRevisions(context.Context,Kind,string,int64,int)(RevisionPage,error)
	Dependencies(context.Context,Kind,string,int)(DependencyReport,error)
}
