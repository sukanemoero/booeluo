package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	coreattr "github.com/sukanemoero/booeluo/internal/core/attributes"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/knowledge"
	"github.com/sukanemoero/booeluo/internal/core/relationships"
	"github.com/sukanemoero/booeluo/internal/core/views"
)

type fingerprintRef struct {
	ID string
	Revision int
	Generation int64
	Media string
	Fingerprint relationships.Fingerprint
}

// Same owner's candidate search is serialized, short and entirely local;
// no network calls while transaction locks are held. Existing imagebox and
// CompleteStepWith supply decoding limits, lease and generation fencing.
func commitImageRelationships(ctx context.Context,tx pgx.Tx,job jobs.Job,st jobs.Step,m coreattr.Measurement,fp relationships.Fingerprint)error{
	if err:=fp.Validate();err!=nil{return err}
	if fp.Width!=m.OrientedWidth||fp.Height!=m.OrientedHeight{return jobs.ErrInvalidArgument}
	var owner,media string
	if err:=tx.QueryRow(ctx,`SELECT a.owner_principal,s.media_type FROM assets a JOIN asset_storage s ON s.asset_id=a.id AND s.asset_revision=$2 WHERE a.id=$1`,job.AssetID,job.AssetRevision).Scan(&owner,&media);err!=nil{return err}
	if _,err:=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended('image-relations:' || $1,0))`,owner);err!=nil{return err}
	data,err:=json.Marshal(fp);if err!=nil{return err}
	if _,err:=tx.Exec(ctx,`INSERT INTO image_fingerprints(asset_id,revision,generation,source_sha256,algorithm,pixel_sha256,bands,payload,job_id,step_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`,job.AssetID,job.AssetRevision,job.AssetGeneration,m.Source.StoredSHA256[:],fp.Algorithm,fp.PixelSHA256,fp.Bands(),data,job.ID,st.ID);err!=nil{return err}
	var saved []byte
	if err:=tx.QueryRow(ctx,`SELECT payload FROM image_fingerprints WHERE asset_id=$1 AND revision=$2 AND generation=$3 AND algorithm=$4`,job.AssetID,job.AssetRevision,job.AssetGeneration,fp.Algorithm).Scan(&saved);err!=nil{return err}
	if err:=json.Unmarshal(saved,&fp);err!=nil{return err};if err:=fp.Validate();err!=nil{return err}
	rows,err:=tx.Query(ctx,`SELECT f.asset_id::text,f.revision,f.generation,s.media_type,f.payload
		FROM image_fingerprints f JOIN assets a ON a.id=f.asset_id AND a.current_revision=f.revision AND a.generation=f.generation
		JOIN asset_revisions r ON r.asset_id=a.id AND r.revision=a.current_revision
		JOIN asset_storage s ON s.asset_id=a.id AND s.asset_revision=r.revision AND s.stored_sha256=f.source_sha256
		WHERE f.asset_id<>$1 AND a.owner_principal=$2 AND f.algorithm=$3 AND (f.pixel_sha256=$4 OR f.bands&&$5::text[])
		AND a.lifecycle='active' AND r.lifecycle='active' AND s.state='stored'
		AND NOT EXISTS(SELECT 1 FROM asset_integrity ai WHERE ai.asset_id=a.id AND (ai.quarantined OR ai.status<>'active'))
		AND NOT EXISTS(SELECT 1 FROM deletion_intents di WHERE di.asset_id=a.id AND di.state='requested')
		ORDER BY (f.pixel_sha256=$4) DESC,f.created_at DESC,f.asset_id LIMIT 128 FOR SHARE OF a,r,s`,
		job.AssetID,owner,fp.Algorithm,fp.PixelSHA256,fp.Bands())
	if err!=nil{return err}
	var candidates []fingerprintRef
	for rows.Next(){var c fingerprintRef;var raw []byte;if err:=rows.Scan(&c.ID,&c.Revision,&c.Generation,&c.Media,&raw);err!=nil{rows.Close();return err}
		if err:=json.Unmarshal(raw,&c.Fingerprint);err!=nil{rows.Close();return err}
		if err:=c.Fingerprint.Validate();err!=nil{rows.Close();return err}
		candidates=append(candidates,c)}
	err=rows.Err();rows.Close();if err!=nil{return err}
	for _,other:=range candidates{
		for _,e:=range relationships.Compare(fp,other.Fingerprint,media,other.Media){
			aID,aRev,aGen,bID,bRev,bGen:=job.AssetID,job.AssetRevision,job.AssetGeneration,other.ID,other.Revision,other.Generation
			if e.Reverse||(!e.Directed&&aID>bID){aID,bID=bID,aID;aRev,bRev=bRev,aRev;aGen,bGen=bGen,aGen}
			raw,err:=json.Marshal(e);if err!=nil{return err}
			if _,err:=tx.Exec(ctx,`INSERT INTO image_relationship_evidence(a_asset_id,a_revision,a_generation,b_asset_id,b_revision,b_generation,algorithm,relation,directed,evidence,job_id,step_id)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT DO NOTHING`,aID,aRev,aGen,bID,bRev,bGen,fp.Algorithm,e.Relation,e.Directed,raw,job.ID,st.ID);err!=nil{return err}
		}
	}
	return nil
}

// Relationships reads only current authorized endpoints and their bound
// generations. Evidence has its own stable identity and is not overwritten
// by a re-run or projected into destructive storage operations.
func(s *ViewStore) Relationships(ctx context.Context,v knowledge.Viewer,id,after,kind string,limit int)(views.RelationshipPage,error){
	out:=views.RelationshipPage{AssetID:id,Relationships:[]views.ImageRelationship{}}
	err:=WithTx(ctx,s.pool,func(tx pgx.Tx)error{
		var gen int64
		var ready,computed bool
		err:=tx.QueryRow(ctx,`SELECT a.current_revision,a.generation,
			a.lifecycle='active' AND r.lifecycle='active' AND coalesce(s.state='stored',false)
			AND NOT EXISTS(SELECT 1 FROM asset_integrity ai WHERE ai.asset_id=a.id AND (ai.quarantined OR ai.status<>'active'))
			AND NOT EXISTS(SELECT 1 FROM deletion_intents di WHERE di.asset_id=a.id AND di.state='requested'),
			EXISTS(SELECT 1 FROM image_fingerprints f WHERE f.asset_id=a.id AND f.revision=a.current_revision AND f.generation=a.generation AND f.algorithm=$3)
			FROM assets a JOIN asset_revisions r ON r.asset_id=a.id AND r.revision=a.current_revision
			LEFT JOIN asset_storage s ON s.asset_id=a.id AND s.asset_revision=r.revision
			WHERE a.id=$1 AND a.lifecycle='active' AND ($2::text IS NULL OR a.owner_principal=$2)
			AND ($2::text IS NULL OR NOT EXISTS(SELECT 1 FROM asset_integrity ai WHERE ai.asset_id=a.id AND ai.quarantined))
			FOR SHARE OF a,r`,id,ownerArg(v),relationships.Algorithm).Scan(&out.Revision,&gen,&ready,&computed)
		if errors.Is(err,pgx.ErrNoRows){return jobs.ErrNotFound};if err!=nil{return err}
		if !ready{out.AnalysisState="unavailable";return nil}
		out.AnalysisState="not_computed";if computed{out.AnalysisState="available"}
		var cursor *string;if after!=""{cursor=&after}
		rows,err:=tx.Query(ctx,`
			WITH local_rel AS (
				SELECT e.id,e.relation,CASE WHEN NOT e.directed THEN 'symmetric' WHEN e.a_asset_id=$1 THEN 'outgoing' ELSE 'incoming' END direction,
					e.verdict,e.algorithm,CASE WHEN e.a_asset_id=$1 THEN e.b_asset_id ELSE e.a_asset_id END related,
					CASE WHEN e.a_asset_id=$1 THEN e.b_revision ELSE e.a_revision END revision,
					CASE WHEN e.a_asset_id=$1 THEN e.b_generation ELSE e.a_generation END generation,e.evidence,e.created_at
				FROM image_relationship_evidence e WHERE e.algorithm=$7 AND e.verdict NOT IN ('rejected','superseded')
				AND ((e.a_asset_id=$1 AND e.a_revision=$2 AND e.a_generation=$3) OR(e.b_asset_id=$1 AND e.b_revision=$2 AND e.b_generation=$3))
			)
			SELECT e.id::text,e.relation,e.direction,e.verdict,e.algorithm,e.related::text,e.revision,e.evidence,e.created_at
			FROM local_rel e JOIN assets a ON a.id=e.related AND a.current_revision=e.revision AND a.generation=e.generation
			JOIN asset_revisions r ON r.asset_id=a.id AND r.revision=a.current_revision
			JOIN asset_storage s ON s.asset_id=a.id AND s.asset_revision=r.revision
			WHERE a.lifecycle='active' AND r.lifecycle='active' AND s.state='stored'
			AND ($4::text IS NULL OR a.owner_principal=$4)
			AND NOT EXISTS(SELECT 1 FROM asset_integrity ai WHERE ai.asset_id=a.id AND (ai.quarantined OR ai.status<>'active'))
			AND NOT EXISTS(SELECT 1 FROM deletion_intents di WHERE di.asset_id=a.id AND di.state='requested')
			AND ($5::uuid IS NULL OR e.id>$5::uuid) AND ($6='' OR e.relation=$6)
			ORDER BY e.id LIMIT $8`,id,out.Revision,gen,ownerArg(v),cursor,kind,relationships.Algorithm,limit+1)
		if err!=nil{return err};defer rows.Close()
		for rows.Next(){var e views.ImageRelationship;if err:=rows.Scan(&e.ID,&e.Relation,&e.Direction,&e.Verdict,&e.Algorithm,&e.RelatedAssetID,&e.RelatedRevision,&e.Evidence,&e.CreatedAt);err!=nil{return err};e.RelatedLink="/v1/assets/"+e.RelatedAssetID;out.Relationships=append(out.Relationships,e)}
		if len(out.Relationships)>limit{out.Relationships=out.Relationships[:limit];out.NextCursor=out.Relationships[limit-1].ID}
		return rows.Err()
	})
	return out,mapErr(err)
}
