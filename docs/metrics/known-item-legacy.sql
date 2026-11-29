create temp table t as select id, document_id,
 to_tsvector('english', translate(lower(coalesce(nullif((select string_agg(x #>> '{}',' ') from jsonb_path_query(json_body,'strict $.**.text') x),''), regexp_replace(coalesce(body,''),'<[^>]+>',' ','g'))),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco')) ven,
 to_tsvector('french',  translate(lower(coalesce(nullif((select string_agg(x #>> '{}',' ') from jsonb_path_query(json_body,'strict $.**.text') x),''), regexp_replace(coalesce(body,''),'<[^>]+>',' ','g'))),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco')) vfr
 from published_material_view where document_id = any(:'ids'::uuid[]);
create temp table p as select
 websearch_to_tsquery('english', translate(lower(:'q'),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco')) qen, websearch_to_tsquery('french', translate(lower(:'q'),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco')) qfr,
 replace(websearch_to_tsquery('english', translate(lower(:'q'),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco'))::text,' & ''',' | ''')::tsquery rqen,
 replace(websearch_to_tsquery('french', translate(lower(:'q'),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco'))::text,' & ''',' | ''')::tsquery rqfr;
select 'STRICT_COUNT', count(*) from t,p where ven @@ qen or vfr @@ qfr;
select 'TOP', stage, id, document_id from (
 select 1 stage, id, document_id, greatest(ts_rank_cd(ven,qen),ts_rank_cd(vfr,qfr)) r from t,p where ven @@ qen or vfr @@ qfr
 union all
 select 2, id, document_id, greatest(ts_rank_cd(ven,rqen),ts_rank_cd(vfr,rqfr)) from t,p where (ven @@ rqen or vfr @@ rqfr) and not (ven @@ qen or vfr @@ qfr)
) z order by stage, r desc limit 5;
