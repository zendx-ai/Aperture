package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
)

const schemaVersion = 6

// Older readers would ignore a profile's expected exit IP. Raise the
// minimum reader version when adding the ordered public inventory index.
const proxyCreated = "COALESCE(json_extract(data,'$.createdAt'),'')"
const proxyIndexSchema = `CREATE INDEX IF NOT EXISTS proxy_created ON documents(` + proxyCreated + `,id) WHERE kind='proxy';`

const operationSchema = `
 CREATE TABLE operations(id TEXT PRIMARY KEY, created_at TEXT NOT NULL, status TEXT NOT NULL, session_id TEXT, data TEXT NOT NULL);
 CREATE INDEX operations_created ON operations(created_at,id);
 CREATE INDEX operations_status ON operations(status);
 CREATE INDEX collection_summaries ON documents(json_set(json_remove(data,'$.records'),'$.recordCount',COALESCE(json_array_length(data,'$.records'),0))) WHERE kind='collection';`
const wave3Schema = `
 CREATE INDEX IF NOT EXISTS profile_proxy ON documents(json_extract(data,'$.proxyId')) WHERE kind='profile';
 CREATE INDEX IF NOT EXISTS profile_group ON documents(json_extract(data,'$.groupId')) WHERE kind='profile';
 CREATE INDEX IF NOT EXISTS profile_trashed ON documents(json_extract(data,'$.trashedAt')) WHERE kind='profile';
 CREATE INDEX IF NOT EXISTS artifact_owner ON documents(json_extract(data,'$.owner.kind'),json_extract(data,'$.owner.id')) WHERE kind='artifact';
 CREATE INDEX IF NOT EXISTS artifact_created ON documents(json_extract(data,'$.createdAt')) WHERE kind='artifact';
 CREATE INDEX IF NOT EXISTS run_profile ON documents(json_extract(data,'$.config.profileId'),json_extract(data,'$.status')) WHERE kind='run';
 CREATE INDEX IF NOT EXISTS run_status ON documents(json_extract(data,'$.status'),json_extract(data,'$.endedAt')) WHERE kind='run';
 CREATE INDEX IF NOT EXISTS template_group ON documents(json_extract(data,'$.groupId')) WHERE kind='template';
 CREATE INDEX IF NOT EXISTS operations_settled ON operations(json_extract(data,'$.reconciliation.at'),created_at,id);`

// IndexExpr constants mirror the wave3Schema partial index expressions verbatim so SQLite uses them.
const (
	ExprProfileProxy   = "json_extract(data,'$.proxyId')"
	ExprProfileGroup   = "json_extract(data,'$.groupId')"
	ExprProfileTrashed = "json_extract(data,'$.trashedAt')"
	ExprArtifactOwnerK = "json_extract(data,'$.owner.kind')"
	ExprArtifactOwnerI = "json_extract(data,'$.owner.id')"
	ExprArtifactCreate = "json_extract(data,'$.createdAt')"
	ExprRunProfile     = "json_extract(data,'$.config.profileId')"
	ExprRunStatus      = "json_extract(data,'$.status')"
	ExprRunEnded       = "json_extract(data,'$.endedAt')"
	ExprTemplateGroup  = "json_extract(data,'$.groupId')"
	ExprOpReconciled   = "json_extract(data,'$.reconciliation.at')"
)

const wave3SQL = `
 DROP TRIGGER IF EXISTS v5_abort_trig;
 DROP TABLE IF EXISTS v5_abort;
 DROP TABLE IF EXISTS v5_ipv6_tail4;
 DROP TABLE IF EXISTS v5_ipv6_tokens;
 DROP TABLE IF EXISTS v5_ipv6;
 DROP TABLE IF EXISTS v5_ipv4_check;
 DROP TABLE IF EXISTS v5_profiles;
 DROP TABLE IF EXISTS v5_artifacts;
 CREATE TEMP TABLE v5_abort(msg TEXT NOT NULL);
 CREATE TEMP TRIGGER v5_abort_trig BEFORE INSERT ON v5_abort BEGIN
   SELECT RAISE(ABORT, NEW.msg);
 END;

 CREATE TEMP TABLE v5_profiles (
   profile_id TEXT PRIMARY KEY,
   profile_name TEXT NOT NULL,
   proxy_type TEXT NOT NULL,
   secret_present INTEGER NOT NULL,
   secret TEXT,
   raw_server TEXT,
   has_scheme INTEGER NOT NULL DEFAULT 0,
   scheme TEXT,
   rest TEXT,
   is_v6 INTEGER NOT NULL DEFAULT 0,
   host TEXT,
   port_text TEXT,
   port INTEGER,
   has_username INTEGER NOT NULL DEFAULT 0,
   has_password INTEGER NOT NULL DEFAULT 0,
   proxy_id TEXT,
   bad_reason TEXT
 );

 INSERT INTO v5_profiles(
   profile_id, profile_name, proxy_type, secret_present, secret, raw_server,
   has_username, has_password, bad_reason
 )
 SELECT
   id,
   CASE
     WHEN json_valid(data) = 1 AND json_type(data) = 'object' AND json_type(data,'$.name') = 'text'
       THEN COALESCE(NULLIF(trim(json_extract(data,'$.name')), ''), id)
     ELSE id
   END,
   CASE
     WHEN json_valid(data) = 1 AND json_type(data) = 'object' THEN COALESCE(json_type(data,'$.proxy'), 'null')
     ELSE 'invalid'
   END,
   CASE WHEN secret IS NOT NULL AND typeof(secret) = 'text' AND secret <> '' THEN 1 ELSE 0 END,
   secret,
   CASE
     WHEN json_valid(data) = 1 AND json_type(data) = 'object' AND json_type(data,'$.proxy') = 'object'
       AND json_type(data,'$.proxy.server') = 'text'
       THEN json_extract(data,'$.proxy.server')
     ELSE NULL
   END,
   CASE
     WHEN json_valid(data) = 1 AND json_type(data) = 'object' AND json_type(data,'$.proxy') = 'object'
       AND json_type(data,'$.proxy.hasUsername') = 'true' THEN 1
     ELSE 0
   END,
   CASE
     WHEN json_valid(data) = 1 AND json_type(data) = 'object' AND json_type(data,'$.proxy') = 'object'
       AND json_type(data,'$.proxy.hasPassword') = 'true' THEN 1
     ELSE 0
   END,
   CASE
     WHEN id = '' OR length(CAST(id AS BLOB)) > 120 OR id IN ('.', '..') OR instr(id, '/') > 0 OR instr(id, '\') > 0 OR instr(id, char(0)) > 0
       THEN 'invalid profile id'
     WHEN json_valid(data) <> 1 OR json_type(data) <> 'object'
       THEN 'profile document is not a JSON object'
     WHEN json_type(data,'$.id') IS NOT NULL AND (json_type(data,'$.id') <> 'text' OR json_extract(data,'$.id') <> id)
       THEN 'embedded profile id mismatch'
     WHEN json_type(data,'$.proxyId') IS NOT NULL AND json_type(data,'$.proxyId') <> 'null'
       THEN 'unexpected proxyId in v4 profile document'
     WHEN COALESCE(json_type(data,'$.proxy'), 'null') = 'null'
       THEN CASE
         WHEN secret IS NOT NULL AND (typeof(secret) <> 'text' OR secret <> '')
           THEN 'direct profile carries unexpected proxy secret'
         ELSE NULL
       END
     WHEN json_type(data,'$.proxy') <> 'object'
       THEN 'malformed proxy object'
     WHEN secret IS NULL OR typeof(secret) <> 'text' OR secret = ''
       THEN 'proxied profile missing sealed secret'
     WHEN json_type(data,'$.proxy.server') <> 'text' OR COALESCE(json_extract(data,'$.proxy.server'), '') = ''
       THEN 'missing proxy server'
     WHEN COALESCE(json_type(data,'$.proxy.hasUsername'), 'false') NOT IN ('true', 'false')
       OR COALESCE(json_type(data,'$.proxy.hasPassword'), 'false') NOT IN ('true', 'false')
       THEN 'malformed proxy credential flags'
     ELSE NULL
   END
 FROM documents
 WHERE kind = 'profile';

 UPDATE v5_profiles
 SET
   has_scheme = CASE WHEN instr(raw_server, '://') > 0 THEN 1 ELSE 0 END,
   scheme = CASE
     WHEN instr(raw_server, '://') > 0 THEN lower(substr(raw_server, 1, instr(raw_server, '://') - 1))
     ELSE 'http'
   END,
   rest = CASE
     WHEN instr(raw_server, '://') > 0 THEN CASE
       WHEN substr(substr(raw_server, instr(raw_server, '://') + 3), length(substr(raw_server, instr(raw_server, '://') + 3)), 1) = '/'
         AND instr(substr(raw_server, instr(raw_server, '://') + 3), '?') = 0
         AND instr(substr(raw_server, instr(raw_server, '://') + 3), '#') = 0
         AND substr(raw_server, instr(raw_server, '://') + 3) <> '/'
       THEN substr(substr(raw_server, instr(raw_server, '://') + 3), 1, length(substr(raw_server, instr(raw_server, '://') + 3)) - 1)
       ELSE substr(raw_server, instr(raw_server, '://') + 3)
     END
     ELSE raw_server
   END,
   bad_reason = CASE
     WHEN length(CAST(raw_server AS BLOB)) > 2000
       OR instr(raw_server, char(0)) > 0
       OR raw_server GLOB '*[ '||char(1)||'-'||char(31)||char(127)||']*'
       THEN 'invalid proxy server characters or length'
     WHEN instr(raw_server, '://') > 0 AND lower(substr(raw_server, 1, instr(raw_server, '://') - 1)) NOT IN ('http', 'https', 'socks5')
       THEN 'unsupported proxy scheme'
     ELSE NULL
   END
 WHERE proxy_type = 'object' AND bad_reason IS NULL;

 UPDATE v5_profiles
 SET
   bad_reason = CASE
     WHEN rest = '' OR instr(rest, '@') > 0 OR instr(rest, '/') > 0 OR instr(rest, '?') > 0 OR instr(rest, '#') > 0
       THEN 'proxy authority contains disallowed components'
     WHEN substr(rest, 1, 1) = '[' THEN CASE
       WHEN instr(rest, ']') <= 2 THEN 'malformed bracketed proxy host'
       WHEN substr(rest, instr(rest, ']') + 1) = '' AND has_scheme = 0 THEN 'bare proxy host missing port'
       WHEN substr(rest, instr(rest, ']') + 1) <> '' AND substr(substr(rest, instr(rest, ']') + 1), 1, 1) <> ':' THEN 'malformed port after bracketed host'
       WHEN substr(rest, instr(rest, ']') + 1) = ':' THEN 'empty proxy port'
       ELSE NULL
     END
     WHEN instr(rest, '[') > 0 OR instr(rest, ']') > 0 THEN 'unmatched brackets in proxy host'
     WHEN instr(rest, ':') = 0 AND has_scheme = 0 THEN 'bare proxy host missing port'
     WHEN instr(rest, ':') > 0 AND (
       instr(rest, ':') = 1
       OR substr(rest, instr(rest, ':') + 1) = ''
       OR instr(substr(rest, instr(rest, ':') + 1), ':') > 0
     ) THEN 'malformed unbracketed proxy host or port'
     ELSE NULL
   END,
   is_v6 = CASE WHEN substr(rest, 1, 1) = '[' THEN 1 ELSE 0 END,
   host = CASE
     WHEN substr(rest, 1, 1) = '[' AND instr(rest, ']') > 2 THEN substr(rest, 2, instr(rest, ']') - 2)
     WHEN instr(rest, ':') > 0 THEN substr(rest, 1, instr(rest, ':') - 1)
     ELSE rest
   END,
   port_text = CASE
     WHEN substr(rest, 1, 1) = '[' AND instr(rest, ']') > 2 THEN CASE
       WHEN substr(rest, instr(rest, ']') + 1) = '' THEN ''
       WHEN substr(substr(rest, instr(rest, ']') + 1), 1, 1) = ':' THEN substr(rest, instr(rest, ']') + 2)
       ELSE ''
     END
     WHEN instr(rest, ':') > 0 THEN substr(rest, instr(rest, ':') + 1)
     ELSE ''
   END
 WHERE proxy_type = 'object' AND bad_reason IS NULL;

 UPDATE v5_profiles
 SET
   port = CASE
     WHEN port_text = '' THEN CASE scheme WHEN 'http' THEN 80 WHEN 'https' THEN 443 WHEN 'socks5' THEN 1080 END
     WHEN length(port_text) <= 5 AND port_text NOT GLOB '*[^0-9]*' AND CAST(port_text AS INTEGER) BETWEEN 1 AND 65535 THEN CAST(port_text AS INTEGER)
     ELSE NULL
   END,
   bad_reason = CASE
     WHEN port_text <> '' AND (length(port_text) > 5 OR port_text GLOB '*[^0-9]*' OR CAST(port_text AS INTEGER) < 1 OR CAST(port_text AS INTEGER) > 65535)
       THEN 'invalid proxy port'
     WHEN is_v6 = 0 AND (
       host = '' OR length(CAST(host AS BLOB)) > 253
       OR substr(host, 1, 1) = '.' OR host LIKE '%..%'
       OR host GLOB '*[\[\]:%\\@/?# '||char(1)||'-'||char(31)||char(127)||']*'
     ) THEN 'invalid proxy hostname'
     ELSE NULL
   END
 WHERE proxy_type = 'object' AND bad_reason IS NULL;

 -- Reject numeric dotted strings that are invalid IPv4 addresses (for example 999.1.1.1).
 CREATE TEMP TABLE v5_ipv4_check AS
 WITH RECURSIVE segs(profile_id, rem, idx, seg) AS (
   SELECT profile_id, host || '.', 0, ''
   FROM v5_profiles
   WHERE proxy_type = 'object' AND bad_reason IS NULL AND is_v6 = 0 AND host NOT GLOB '*[^0-9.]*'
   UNION ALL
   SELECT profile_id, substr(rem, instr(rem, '.') + 1), idx + 1, substr(rem, 1, instr(rem, '.') - 1)
   FROM segs
   WHERE rem <> '' AND idx < 6
 )
 SELECT
   profile_id,
   COUNT(*) AS parts,
   SUM(CASE WHEN seg <> '' AND length(seg) <= 3 AND seg NOT GLOB '*[^0-9]*' AND (seg = '0' OR substr(seg, 1, 1) <> '0') AND CAST(seg AS INTEGER) BETWEEN 0 AND 255 THEN 1 ELSE 0 END) AS ok_parts
 FROM segs
 WHERE idx > 0
 GROUP BY profile_id;

 UPDATE v5_profiles
 SET bad_reason = 'invalid IPv4 proxy host'
 WHERE profile_id IN (SELECT profile_id FROM v5_ipv4_check WHERE parts <> 4 OR ok_parts <> 4);
 DROP TABLE v5_ipv4_check;

 -- Validate bracketed IPv6 hosts (with optional %zone) via recursive group parsing.
 CREATE TEMP TABLE v5_ipv6(
   profile_id TEXT PRIMARY KEY,
   addr TEXT NOT NULL,
   zone TEXT,
   zone_bad INTEGER NOT NULL
 );
 INSERT INTO v5_ipv6(profile_id, addr, zone, zone_bad)
 SELECT
   profile_id,
   CASE WHEN instr(host, '%') > 0 THEN substr(host, 1, instr(host, '%') - 1) ELSE host END,
   CASE WHEN instr(host, '%') > 0 THEN substr(host, instr(host, '%') + 1) ELSE NULL END,
   CASE
     WHEN instr(host, '%') > 0 AND (
       substr(host, instr(host, '%') + 1) = ''
       OR substr(host, instr(host, '%') + 1) GLOB '*[%:@/?#\\ '||char(1)||'-'||char(31)||char(127)||']*'
     ) THEN 1
     ELSE 0
   END
 FROM v5_profiles
 WHERE proxy_type = 'object' AND bad_reason IS NULL AND is_v6 = 1;

 UPDATE v5_profiles
 SET bad_reason = 'invalid IPv6 proxy host'
 WHERE profile_id IN (
   SELECT profile_id FROM v5_ipv6
   WHERE zone_bad = 1
     OR addr = ''
     OR instr(addr, ':') = 0
     OR addr GLOB '*[^0-9a-fA-F:.]*'
     OR instr(addr, ':::') > 0
     OR (length(addr) - length(replace(addr, '::', ''))) > 2
     OR (substr(addr, 1, 1) = ':' AND substr(addr, 1, 2) <> '::')
     OR (substr(addr, -1, 1) = ':' AND substr(addr, -2, 2) <> '::')
 );

 CREATE TEMP TABLE v5_ipv6_tokens AS
 WITH RECURSIVE tok(profile_id, src, idx, piece, is_last) AS (
   SELECT
     v.profile_id,
     trim(replace(v.addr, '::', ':@:'), ':') || ':',
     0,
     '',
     0
   FROM v5_ipv6 v
   JOIN v5_profiles p ON p.profile_id = v.profile_id
   WHERE p.bad_reason IS NULL
   UNION ALL
   SELECT
     profile_id,
     substr(src, instr(src, ':') + 1),
     idx + 1,
     substr(src, 1, instr(src, ':') - 1),
     CASE WHEN substr(src, instr(src, ':') + 1) = '' THEN 1 ELSE 0 END
   FROM tok
   WHERE src <> '' AND idx < 16
 )
 SELECT profile_id, idx, piece, is_last FROM tok WHERE idx > 0;

 CREATE TEMP TABLE v5_ipv6_tail4 AS
 WITH RECURSIVE oct(profile_id, rem, idx, seg) AS (
   SELECT profile_id, piece || '.', 0, ''
   FROM v5_ipv6_tokens
   WHERE is_last = 1 AND instr(piece, '.') > 0
   UNION ALL
   SELECT profile_id, substr(rem, instr(rem, '.') + 1), idx + 1, substr(rem, 1, instr(rem, '.') - 1)
   FROM oct
   WHERE rem <> '' AND idx < 6
 )
 SELECT
   profile_id,
   COUNT(*) AS parts,
   SUM(CASE WHEN seg <> '' AND length(seg) <= 3 AND seg NOT GLOB '*[^0-9]*' AND (seg = '0' OR substr(seg, 1, 1) <> '0') AND CAST(seg AS INTEGER) BETWEEN 0 AND 255 THEN 1 ELSE 0 END) AS ok_parts
 FROM oct
 WHERE idx > 0
 GROUP BY profile_id;

 UPDATE v5_profiles
 SET bad_reason = 'invalid IPv6 proxy host'
 WHERE is_v6 = 1 AND bad_reason IS NULL AND profile_id IN (
   SELECT t.profile_id
   FROM v5_ipv6_tokens t
   LEFT JOIN v5_ipv6_tail4 f ON f.profile_id = t.profile_id
   GROUP BY t.profile_id
   HAVING
     SUM(CASE
       WHEN t.piece = '@' THEN 0
       WHEN t.is_last = 1 AND instr(t.piece, '.') > 0 THEN CASE
         WHEN f.parts = 4 AND f.ok_parts = 4 THEN 0 ELSE 1
       END
       WHEN length(t.piece) BETWEEN 1 AND 4 AND t.piece NOT GLOB '*[^0-9a-fA-F]*' THEN 0
       ELSE 1
     END) > 0
     OR (
       MAX(CASE WHEN t.piece = '@' THEN 1 ELSE 0 END) > 0
       AND SUM(CASE WHEN t.piece = '@' THEN 0 WHEN t.is_last = 1 AND instr(t.piece, '.') > 0 THEN 2 ELSE 1 END) > 7
     )
     OR (
       MAX(CASE WHEN t.piece = '@' THEN 1 ELSE 0 END) = 0
       AND SUM(CASE WHEN t.piece = '@' THEN 0 WHEN t.is_last = 1 AND instr(t.piece, '.') > 0 THEN 2 ELSE 1 END) <> 8
     )
 );
 DROP TABLE v5_ipv6_tail4;
 DROP TABLE v5_ipv6_tokens;
 DROP TABLE v5_ipv6;

 -- Assign deterministic legacy proxy IDs (keeping <= 120 bytes).
 WITH numbered AS (
   SELECT profile_id, row_number() OVER (ORDER BY CAST(profile_id AS BLOB)) AS rn
   FROM v5_profiles
   WHERE proxy_type = 'object' AND bad_reason IS NULL
 )
 UPDATE v5_profiles
 SET proxy_id = (
   SELECT CASE
     WHEN length(CAST(v5_profiles.profile_id AS BLOB)) <= 107 THEN 'proxy-legacy-' || v5_profiles.profile_id
     ELSE 'p5-' || printf('%06d', numbered.rn)
   END
   FROM numbered
   WHERE numbered.profile_id = v5_profiles.profile_id
 )
 WHERE proxy_type = 'object' AND bad_reason IS NULL;

 UPDATE v5_profiles
 SET bad_reason = 'proxy id already exists in workspace'
 WHERE proxy_type = 'object' AND bad_reason IS NULL
   AND EXISTS (SELECT 1 FROM documents d WHERE d.kind = 'proxy' AND d.id = v5_profiles.proxy_id);

 INSERT INTO v5_abort(msg)
 SELECT 'v5 migration failed: profile ' || profile_id || ': ' || bad_reason
 FROM v5_profiles
 WHERE bad_reason IS NOT NULL
 ORDER BY CAST(profile_id AS BLOB)
 LIMIT 1;

 -- Stage and validate missing artifact owners.
 CREATE TEMP TABLE v5_artifacts (
   artifact_id TEXT PRIMARY KEY,
   run_owners TEXT NOT NULL,
   run_count INTEGER NOT NULL DEFAULT 0,
   session_id TEXT,
   session_count INTEGER NOT NULL DEFAULT 0,
   profile_id TEXT,
   owner_kind TEXT,
   owner_id TEXT,
   bad_reason TEXT
 );

 INSERT INTO v5_artifacts(artifact_id, run_owners, run_count, session_id, session_count, profile_id, bad_reason)
 SELECT
   a.id,
   '',
   0,
   NULL,
   0,
   CASE
     WHEN json_valid(a.data) = 1 AND json_type(a.data) = 'object' AND json_type(a.data,'$.profileId') = 'text'
       THEN trim(json_extract(a.data,'$.profileId'))
     ELSE NULL
   END,
   CASE
     WHEN json_valid(a.data) <> 1 OR json_type(a.data) <> 'object' THEN 'artifact document is not a JSON object'
     WHEN a.id = '' THEN 'empty artifact id'
     ELSE NULL
   END
 FROM documents a
 WHERE a.kind = 'artifact' AND json_type(a.data,'$.owner') IS NULL;

 UPDATE v5_artifacts
 SET
   run_count = (
     SELECT COUNT(DISTINCT ref_id) FROM (
       SELECT r.id AS ref_id
       FROM documents r, json_each(r.data,'$.result.artifactIds') e
       WHERE r.kind = 'run' AND json_type(r.data,'$.result.artifactIds') = 'array' AND e.value = v5_artifacts.artifact_id
       UNION
       SELECT substr(re.id, 1, instr(re.id, ':') - 1) AS ref_id
       FROM documents re
       WHERE re.kind = 'run-export' AND instr(re.id, ':') > 1 AND json_extract(re.data,'$') = v5_artifacts.artifact_id
     )
   ),
   run_owners = COALESCE((
     SELECT MIN(ref_id) FROM (
       SELECT r.id AS ref_id
       FROM documents r, json_each(r.data,'$.result.artifactIds') e
       WHERE r.kind = 'run' AND json_type(r.data,'$.result.artifactIds') = 'array' AND e.value = v5_artifacts.artifact_id
       UNION
       SELECT substr(re.id, 1, instr(re.id, ':') - 1) AS ref_id
       FROM documents re
       WHERE re.kind = 'run-export' AND instr(re.id, ':') > 1 AND json_extract(re.data,'$') = v5_artifacts.artifact_id
     )
   ), ''),
   session_count = (
     SELECT COUNT(DISTINCT COALESCE(NULLIF(json_extract(dl.data,'$.sessionId'), ''), substr(dl.kind, 10)))
     FROM documents dl
     WHERE dl.kind LIKE 'download:%' AND json_extract(dl.data,'$.download.artifactId') = v5_artifacts.artifact_id
   ),
   session_id = (
     SELECT MIN(COALESCE(NULLIF(json_extract(dl.data,'$.sessionId'), ''), substr(dl.kind, 10)))
     FROM documents dl
     WHERE dl.kind LIKE 'download:%' AND json_extract(dl.data,'$.download.artifactId') = v5_artifacts.artifact_id
   )
 WHERE bad_reason IS NULL;

 UPDATE v5_artifacts
 SET
   owner_kind = CASE
     WHEN run_count > 1 OR session_count > 1 OR (run_count = 1 AND session_count = 1) THEN NULL
     WHEN run_count = 1 THEN 'run'
     WHEN session_count = 1 THEN 'session'
     WHEN profile_id IS NOT NULL AND profile_id <> '' THEN 'profile'
     ELSE NULL
   END,
   owner_id = CASE
     WHEN run_count > 1 OR session_count > 1 OR (run_count = 1 AND session_count = 1) THEN NULL
     WHEN run_count = 1 THEN run_owners
     WHEN session_count = 1 THEN session_id
     WHEN profile_id IS NOT NULL AND profile_id <> '' THEN profile_id
     ELSE NULL
   END,
   bad_reason = CASE
     WHEN bad_reason IS NOT NULL THEN bad_reason
     WHEN run_count > 1 OR session_count > 1 OR (run_count = 1 AND session_count = 1) THEN 'artifact has conflicting owners'
     WHEN run_count = 0 AND session_count = 0 AND (profile_id IS NULL OR profile_id = '') THEN 'artifact has no owner or profileId'
     ELSE NULL
   END;

 INSERT INTO v5_abort(msg)
 SELECT 'v5 migration failed: artifact ' || artifact_id || ': ' || bad_reason
 FROM v5_artifacts
 WHERE bad_reason IS NOT NULL
 ORDER BY CAST(artifact_id AS BLOB)
 LIMIT 1;

 -- Apply verified proxy creations and profile/artifact updates.
 INSERT INTO documents(kind, id, data, secret)
 SELECT
   'proxy',
   proxy_id,
   json_object(
     'id', proxy_id,
     'name', trim(substr(CASE WHEN length(profile_name) > 94 THEN substr(profile_name, 1, 94) ELSE profile_name END || ' proxy', 1, 100)),
     'scheme', scheme,
     'host', host,
     'port', port,
     'hasUsername', json(CASE WHEN has_username = 1 THEN 'true' ELSE 'false' END),
     'hasPassword', json(CASE WHEN has_password = 1 THEN 'true' ELSE 'false' END),
     'changeIpUrlSet', json('false'),
     'tags', json('[]'),
     'revision', 1,
     'legacy', json('true'),
     'lastCheck', NULL,
     'acceptedProxyCountry', NULL,
     'createdAt', strftime('%Y-%m-%dT%H:%M:%fZ','now'),
     'updatedAt', strftime('%Y-%m-%dT%H:%M:%fZ','now')
   ),
   secret
 FROM v5_profiles
 WHERE proxy_type = 'object';

 UPDATE documents
 SET
   data = json_set(
     json_remove(data, '$.proxy', '$.mode', '$.disposable'),
     '$.proxyId', (SELECT p.proxy_id FROM v5_profiles p WHERE p.profile_id = documents.id),
     '$.groupId', CASE WHEN json_type(data,'$.groupId') = 'text' AND json_extract(data,'$.groupId') <> '' THEN json_extract(data,'$.groupId') ELSE NULL END,
     '$.trashedAt', CASE WHEN json_type(data,'$.trashedAt') = 'text' AND json_extract(data,'$.trashedAt') <> '' THEN json_extract(data,'$.trashedAt') ELSE NULL END,
     '$.purging', json('false'),
     '$.strictProxy', json('false'),
     '$.tags', CASE WHEN json_type(data,'$.tags') = 'array' THEN json(json_extract(data,'$.tags')) ELSE json('[]') END
   ),
   secret = NULL
 WHERE kind = 'profile';

 UPDATE documents
 SET data = json_set(
   data,
   '$.owner',
   json_object(
     'kind', (SELECT a.owner_kind FROM v5_artifacts a WHERE a.artifact_id = documents.id),
     'id', (SELECT a.owner_id FROM v5_artifacts a WHERE a.artifact_id = documents.id)
   )
 )
 WHERE kind = 'artifact' AND id IN (SELECT artifact_id FROM v5_artifacts);

 DROP TABLE v5_artifacts;
 DROP TABLE v5_profiles;
 DROP TRIGGER v5_abort_trig;
 DROP TABLE v5_abort;`
const schema = `
 CREATE TABLE IF NOT EXISTS documents (kind TEXT NOT NULL, id TEXT NOT NULL, data TEXT NOT NULL, secret TEXT, PRIMARY KEY(kind,id));
 CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, status TEXT NOT NULL, data TEXT NOT NULL, lease_hash TEXT);
 CREATE UNIQUE INDEX IF NOT EXISTS one_active_profile ON sessions(profile_id) WHERE status IN ('starting','running');
 CREATE TABLE IF NOT EXISTS requests (id TEXT PRIMARY KEY, hash TEXT NOT NULL, result TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS run_records (sequence INTEGER PRIMARY KEY AUTOINCREMENT, run_id TEXT NOT NULL, record_id TEXT NOT NULL, source_key TEXT NOT NULL, digest TEXT NOT NULL, data TEXT NOT NULL, UNIQUE(run_id,record_id));
 CREATE INDEX IF NOT EXISTS run_records_page ON run_records(run_id,sequence);
 CREATE INDEX IF NOT EXISTS run_records_key ON run_records(run_id,source_key);
 CREATE TABLE IF NOT EXISTS run_events (sequence INTEGER PRIMARY KEY AUTOINCREMENT,run_id TEXT NOT NULL,data TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS run_events_page ON run_events(run_id,sequence);
 CREATE TABLE IF NOT EXISTS run_pages(run_id TEXT NOT NULL,page_sequence INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(run_id,page_sequence));`

type migration struct {
	version int
	sql     string
}

var migrations = []migration{
	{2, schema},
	{3, `UPDATE documents SET data=json_remove(data,'$.mode','$.disposable') WHERE kind='profile';`},
	{4, operationSchema + `
	 INSERT INTO operations(id,created_at,status,session_id,data)
	 SELECT id,COALESCE(json_extract(data,'$.createdAt'),''),COALESCE(json_extract(data,'$.status'),''),json_extract(data,'$.sessionId'),data FROM documents WHERE kind='operation';
	 DELETE FROM documents WHERE kind='operation';`},
	{5, wave3SQL + wave3Schema},
	{6, proxyIndexSchema},
}

func (s *Store) migrate(path string, version int) error {
	for _, m := range migrations {
		if version >= m.version {
			continue
		}
		if err := s.backup(path, version, m.version); err != nil {
			return err
		}
		if err := s.Transaction(func(tx *Tx) error {
			if _, err := tx.tx.Exec(m.sql); err != nil {
				return err
			}
			_, err := tx.tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", m.version))
			return err
		}); err != nil {
			return err
		}
		version = m.version
	}
	return nil
}

func (s *Store) backup(path string, version, target int) error {
	base := fmt.Sprintf("%s.pre-v%d", path, target)
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(base)+".tmp-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err = file.Close(); err != nil {
		return err
	}
	if _, err = s.db.Exec("VACUUM INTO ?", temp); err != nil {
		return err
	}
	if err = verifyBackup(temp, version); err != nil {
		return err
	}
	file, err = os.OpenFile(temp, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = file.Sync()
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	for k := 0; ; k++ {
		backup := base
		if k > 0 {
			backup = fmt.Sprintf("%s.%d", base, k)
		}
		// Link publishes only a verified, synced backup and never replaces one.
		if err = os.Link(temp, backup); os.IsExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		dir, err := os.Open(filepath.Dir(path))
		if err != nil {
			return err
		}
		err = dir.Sync()
		closeErr = dir.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
}

func verifyBackup(path string, version int) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	var check string
	if err = db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return fmt.Errorf("migration backup failed quick_check: %s", check)
	}
	var savedVersion int
	if err = db.QueryRow("PRAGMA user_version").Scan(&savedVersion); err != nil {
		return err
	}
	if savedVersion != version {
		return fmt.Errorf("migration backup version %d does not match workspace version %d", savedVersion, version)
	}
	return nil
}
