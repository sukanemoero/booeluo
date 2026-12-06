package knowledgesvc_test

import (
	"github.com/sukanemoero/booeluo/internal/modules/api"
	"github.com/sukanemoero/booeluo/internal/modules/knowledgesvc"
)

// The facade satisfies the API's service interface.
var _ api.KnowledgeService = (*knowledgesvc.Facade)(nil)
