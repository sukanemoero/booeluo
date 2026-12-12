package providers

import (
	"github.com/sukanemoero/booeluo/internal/core/airegistry"
	"github.com/sukanemoero/booeluo/internal/infrastructure/aiendpoint"
)

// ManagedCapabilities maps a binding declaration to request shapes. This
// declares what a static adapter can plan, not what a remote model proves.
func ManagedCapabilities(binding string) []Capability {
	switch binding {
	case "vision", "content_rating", "regions", "compare":
		return []Capability{CapVision}
	case "embedding", "region_embedding":
		return []Capability{CapEmbeddingText,CapEmbeddingImage}
	case "semantic","affective","subject":
		return []Capability{CapEmbeddingText}
	case "enriched":
		return []Capability{CapEmbeddingText,CapEmbeddingImage,CapEmbeddingMixed}
	case "rerank":
		return []Capability{CapRerankText}
	}
	return nil
}

// ValidateManagedProfile constructs only the appropriate existing
// capability adapter on a non-sending plan client. All errors are
// deliberately reduced to safe codes. No transport or credential exists.
func ValidateManagedProfile(conn ManagedConnection, policy aiendpoint.Policy, profileID string, model airegistry.ModelDraft, p airegistry.ProfileDraft) error {
	if (airegistry.Definition{Profile:&p}).Validate(airegistry.Profiles)!=nil||
		(airegistry.Definition{Model:&model}).Validate(airegistry.Models)!=nil||
		(airegistry.Definition{Profile:&p}).CheckDependency(airegistry.Profiles,airegistry.Definition{Model:&model})!=nil||
		!airegistry.ValidID(airegistry.Profiles,profileID){
		return airegistry.ErrInvalidDraft
	}
	conn.Capabilities=ManagedCapabilities(p.Binding)
	cl,err:=NewManagedPlanClient(conn,policy)
	if err!=nil{return err}
	endpoint,err:=policy.Approve(conn.Definition.BaseURL)
	if err!=nil{return err}
	var route Routing
	if conn.Definition.Dialect=="openrouter" {
		if !endpoint.AllowsUpstreams(p.RoutingOnly){return aiendpoint.ErrNotAllowed}
		required:=true
		route=Routing{Only:append([]string(nil),p.RoutingOnly...),RequireParameters:&required,DataCollection:"deny"}
	}else if len(p.RoutingOnly)!=0{return airegistry.ErrIncompatible}
	var prices Prices
	if p.Prices!=nil{
		prices=Prices{PromptPerM:p.Prices.PromptPerM,CompletionPerM:p.Prices.CompletionPerM,ImagePerM:p.Prices.ImagePerM,RequestUSD:p.Prices.RequestUSD,Snapshot:p.Prices.Snapshot}
		if err:=prices.validate();err!=nil{return airegistry.ErrInvalidDraft}
	}
	var temperature float64
	if p.Temperature!=nil{temperature=*p.Temperature}
	chat:=ChatJSONConfig{Model:model.Name,Routing:route,MaxTokens:p.MaxOutputTokens,Temperature:temperature,Prices:prices}
	switch p.Binding{
	case "vision":
		_,err=NewVision(cl,VisionConfig{AnalysisVersion:VisionAnalysisV3,Model:model.Name,Routing:route,MaxTokens:p.MaxOutputTokens,Temperature:temperature,Prices:prices})
	case "content_rating":
		_,err=NewContentRating(cl,chat)
	case "regions":
		_,err=NewVLMDetector(cl,VLMDetectorConfig{ChatJSONConfig:chat,ID:profileID})
	case "compare":
		_,err=NewCompare(cl,CompareConfig{ChatJSONConfig:chat})
	case "embedding","semantic","affective","subject","region_embedding","enriched":
		_,err=NewEmbeddings(cl,EmbeddingConfig{Model:model.Name,Routing:route,Dimensions:p.Dimensions,Prices:prices})
	case "rerank":
		_,err=NewRerank(cl,RerankConfig{ID:profileID,Model:model.Name,Routing:route,Prices:prices})
	default:
		return airegistry.ErrIncompatible
	}
	if err!=nil{return airegistry.ErrIncompatible}
	return nil
}
