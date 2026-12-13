package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/infrastructure/providers"
	"github.com/sukanemoero/booeluo/internal/modules/aimanager"
	"github.com/sukanemoero/booeluo/internal/modules/aiwire"
)

const legacyImportFile="/etc/booeluo/import/providers.yaml"
const legacyImportSecrets="/run/secrets/ai-import"

// A separate operator process. It never starts HTTP listeners, heartbeats,
// workers, provider clients, migrations or background provider tests.
func runLegacyImport(ctx context.Context,cfg *config.Config,mode,review string,out io.Writer)error{
	if !cfg.ProvidersEnabled()||!cfg.Providers.Managed.Enabled{return errors.New("managed AI must be enabled")}
	if mode=="preview"&&review!=""{return errors.New("review ID is apply-only")}
	policy,err:=aiwire.ManagedPolicy(cfg.Providers.Managed.APIAIManagementConfig);if err!=nil{return err}
	reg,err:=providers.LoadRegistry(legacyImportFile,providers.RegistryOptions{SecretsDir:legacyImportSecrets})
	if err!=nil{return errors.New("cannot load/validate legacy provider YAML; check its v2 schema and use file-backed keys")}
	plan,err:=aimanager.PlanLegacyImport(reg,policy);if err!=nil{return err}
	ctx,cancel:=context.WithTimeout(ctx,2*time.Minute);defer cancel()
	pc,err:=postgres.PoolConfig(cfg.Postgres,"booeluo-ai-import")
	if err!=nil{return errors.New("database configuration unavailable")}
	pool,err:=pgxpool.NewWithConfig(ctx,pc);if err!=nil{return errors.New("database connection unavailable")};defer pool.Close()
	enc:=json.NewEncoder(out);enc.SetIndent("","  ")
	if mode=="preview"{
		state,err:=aimanager.InspectLegacyImport(ctx,pool,plan);if err!=nil{return err}
		return enc.Encode(struct{Plan *aimanager.LegacyImportPlan `json:"plan"`; State aimanager.LegacyImportState `json:"state"`}{plan,state})
	}
	state,err:=aimanager.ApplyLegacyImport(ctx,pool,policy,plan,review,cfg.Providers.Managed.CredentialKeyFile,legacyImportSecrets)
	if err!=nil{return err}
	return enc.Encode(state)
}
