\set ON_ERROR_STOP on
create temp table p as select websearch_to_tsquery('english', translate(lower(:'q'),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco')) qen, websearch_to_tsquery('french', translate(lower(:'q'),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco')) qfr,
 replace(websearch_to_tsquery('english', translate(lower(:'q'),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco'))::text,' & ''',' | ''')::tsquery rqen,
 replace(websearch_to_tsquery('french', translate(lower(:'q'),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco'))::text,' & ''',' | ''')::tsquery rqfr;
create temp table sub as select id, ref, document_id, document_title, to_tsvector('english', translate(lower(coalesce(nullif((select string_agg(t #>> '{}',' ') from jsonb_path_query(json_body,'strict $.**.text') t),''), regexp_replace(coalesce(body,''),'<[^>]+>',' ','g'))),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco')) ven, to_tsvector('french', translate(lower(coalesce(nullif((select string_agg(t #>> '{}',' ') from jsonb_path_query(json_body,'strict $.**.text') t),''), regexp_replace(coalesce(body,''),'<[^>]+>',' ','g'))),'àâäéèêëîïôöùûüçœ','aaaeeeeiioouuuco')) vfr from published_material_view where document_id = any(:'ids'::uuid[]);
\echo --- RELAXED tsquery (en)
select rqen::text from p;
\echo --- STRICT matches (888-doc scope) | RELAXED matches
select (select count(*) from sub,p where ven @@ qen or vfr @@ qfr) as strict, (select count(*) from sub,p where ven @@ rqen or vfr @@ rqfr) as relaxed;
\echo --- RELAXED top5 (888-doc scope): rank | doc | ref
select round(greatest(ts_rank_cd(ven,rqen),ts_rank_cd(vfr,rqfr))::numeric,3), left(document_title,62), ref from sub,p where ven @@ rqen or vfr @@ rqfr order by 1 desc limit 5;
