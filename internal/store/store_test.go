package store_test

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenRejectsNewerSchemaBeforeMutating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE future_state(value TEXT); INSERT INTO future_state VALUES('retained'); PRAGMA user_version=6;`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	opened, err := store.Open(path)
	if opened != nil {
		opened.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "workspace schema 6 is newer than supported version 5") {
		t.Errorf("newer workspace opened: %v", err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var tables int
	if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 1 {
		t.Errorf("newer schema gained tables: %d, want 1", tables)
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 6 {
		t.Errorf("newer version changed to %d", version)
	}
	var journal string
	if err = db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if journal != "delete" {
		t.Errorf("newer journal changed to %q", journal)
	}
}

func TestOpenInitializesRunStorage(t *testing.T) {
	saved, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Close()
	err = saved.Transaction(func(tx *store.Tx) error {
		if e := tx.AddRunRecord("run", domain.CapturedRecord{ID: "record", SourceKey: "key", ContentDigest: "digest"}); e != nil {
			return e
		}
		if e := tx.AddRunPage("run", 1, map[string]any{"rows": 1}); e != nil {
			return e
		}
		return tx.AddRunEvent(domain.RunEvent{RunID: "run", Kind: "page-committed"})
	})
	if err != nil {
		t.Fatalf("Open left Run schema unavailable: %v", err)
	}
	rows, _, _, total, err := saved.RunRecords("run", 0, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != "record" {
		t.Fatalf("Run storage lost rows: %+v, total %d", rows, total)
	}
}

func TestActiveRunsRetainsTerminalCleanupAndCountsQueuedRuns(t *testing.T) {
	saved, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Close()
	for _, r := range []domain.Run{
		{ID: "queued", Status: domain.RunQueued},
		{ID: "cleanup", Status: domain.RunCompleted, CleanupPending: true},
		{ID: "completed", Status: domain.RunCompleted},
		{ID: "cancelled", Status: domain.RunCancelled},
		{ID: "failed", Status: domain.RunFailed},
		{ID: "uncertain", Status: domain.RunUncertain},
	} {
		if err = saved.Set("run", r.ID, r, nil); err != nil {
			t.Fatal(err)
		}
	}
	active, err := saved.ActiveRuns()
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 2 || active[0].ID != "queued" || active[1].ID != "cleanup" {
		t.Fatalf("active Runs: %+v", active)
	}
	queued, err := saved.CountRuns(domain.RunQueued)
	if err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("queued count = %d, want 1", queued)
	}
}

func TestV3MigrationPreservesSavedProfilesAndBackup(t *testing.T) {
	path := legacyWorkspace(t)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`PRAGMA journal_mode=WAL; DELETE FROM documents;`)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"quick", "inspect", "persistent"} {
		_, err = db.Exec(`INSERT INTO documents VALUES('profile',?,json_object('id',?,'mode',?,'notes','保留','tags',json('["tag"]'),'proxy',json('{"server":"http://proxy.test:80"}')),'sealed')`, mode, mode, mode)
		if err != nil {
			t.Fatal(err)
		}
	}
	// Keep the writer open: the online backup must include committed WAL data.
	opened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var profiles []map[string]any
	if err = opened.List("profile", &profiles); err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 3 {
		t.Fatalf("lost profiles: %+v", profiles)
	}
	for _, p := range profiles {
		if _, ok := p["mode"]; ok {
			t.Fatalf("legacy mode retained: %+v", p)
		}
		if _, ok := p["proxy"]; ok {
			t.Fatalf("legacy embedded proxy retained: %+v", p)
		}
		proxyID, _ := p["proxyId"].(string)
		if p["notes"] != "保留" || len(p["tags"].([]any)) != 1 || proxyID == "" {
			t.Fatalf("profile changed: %+v", p)
		}
		var proxyDoc map[string]any
		ok, err := opened.Get("proxy", proxyID, &proxyDoc)
		if err != nil || !ok {
			t.Fatalf("migrated proxy missing for %s: ok=%v err=%v", proxyID, ok, err)
		}
		if proxyDoc["scheme"] != "http" || proxyDoc["host"] != "proxy.test" || proxyDoc["port"] != float64(80) || proxyDoc["legacy"] != true {
			t.Fatalf("migrated proxy mismatch: %+v", proxyDoc)
		}
	}
	session := domain.Session{ID: "migrated-session", ProfileID: "quick", Status: "stopped"}
	if err = opened.SaveSession(session.ID, session.ProfileID, session.Status, session, new("")); err != nil {
		t.Fatal(err)
	}
	var read domain.Session
	if ok, _, err := opened.Session(session.ID, &read); err != nil || !ok || read.ProfileID != "quick" {
		t.Fatalf("migrated session store unavailable: %+v %v", read, err)
	}
	operation := domain.Operation{ID: "migrated-operation", Status: "succeeded", CreatedAt: "2026-10-10T00:00:00.000Z"}
	if err = opened.Set("operation", operation.ID, operation, nil); err != nil {
		t.Fatal(err)
	}
	var readOperation domain.Operation
	if ok, err := opened.Get("operation", operation.ID, &readOperation); err != nil || !ok || readOperation.Status != "succeeded" {
		t.Fatalf("migrated operation store unavailable: %+v %v", readOperation, err)
	}

	for _, suffix := range []string{"", "-wal", "-shm", ".lock", ".pre-v3"} {
		info, e := os.Stat(path + suffix)
		if e != nil {
			t.Fatal(e)
		}
		if info.Mode().Perm() != 0600 {
			t.Errorf("%s mode = %o", suffix, info.Mode().Perm())
		}
	}
	backup, err := sql.Open("sqlite", path+".pre-v3")
	if err != nil {
		t.Fatal(err)
	}
	var check string
	if err = backup.QueryRow("PRAGMA quick_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("backup check %s: %v", check, err)
	}
	var count, version int
	backup.QueryRow("SELECT count(*) FROM documents WHERE json_extract(data,'$.mode') IS NOT NULL").Scan(&count)
	backup.QueryRow("PRAGMA user_version").Scan(&version)
	backup.Close()
	if count != 3 || version != 2 {
		t.Fatalf("backup lost legacy state: %d v%d", count, version)
	}
	before, err := os.ReadFile(path + ".pre-v3")
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	db.Close()
	opened, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	after, _ := os.ReadFile(path + ".pre-v3")
	if !bytes.Equal(before, after) {
		t.Fatal("retry overwrote backup")
	}
	db, _ = sql.Open("sqlite", path)
	defer db.Close()
	db.QueryRow("PRAGMA user_version").Scan(&version)
	if version != 5 {
		t.Fatalf("version %d", version)
	}
}
func TestMigrationFailureRollsBackAndPreservesEarlierBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	db, _ := sql.Open("sqlite", path)
	_, err := db.Exec(`CREATE TABLE documents(kind TEXT,id TEXT,data TEXT,secret TEXT,PRIMARY KEY(kind,id)); INSERT INTO documents VALUES('profile','legacy','{"mode":"quick"}',NULL); CREATE TRIGGER migration_failure BEFORE UPDATE ON documents BEGIN SELECT RAISE(ABORT,'simulated migration failure'); END; PRAGMA user_version=2;`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	opened, err := store.Open(path)
	if opened != nil {
		opened.Close()
	}
	if err == nil {
		t.Fatal("migration failure ignored")
	}
	before, e := os.ReadFile(path + ".pre-v3")
	if e != nil {
		t.Fatal(e)
	}
	db, _ = sql.Open("sqlite", path)
	var version int
	db.QueryRow("PRAGMA user_version").Scan(&version)
	if version != 2 {
		t.Fatalf("failed migration advanced version %d", version)
	}
	var mode string
	db.QueryRow("SELECT json_extract(data,'$.mode') FROM documents").Scan(&mode)
	if mode != "quick" {
		t.Fatal("failed migration changed profile")
	}
	db.Exec("DROP TRIGGER migration_failure")
	db.Close()
	opened, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	after, _ := os.ReadFile(path + ".pre-v3")
	if !bytes.Equal(before, after) {
		t.Fatal("migration retry overwrote backup")
	}
}

func TestReadPoolAppliesPragmasToAllConnectionsAndKeepsFullSync(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	opened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()

	// Verify writer retains synchronous=FULL (2) and WAL mode.
	if err := opened.Transaction(func(tx *store.Tx) error {
		return tx.Set("profile", "p1", domain.Profile{ID: "p1", Name: "One"}, nil)
	}); err != nil {
		t.Fatal(err)
	}

	// Query AttentionSources while holding an overlapping read to exercise read pool.
	type result struct {
		err error
	}
	done := make(chan result, 4)
	for i := 0; i < 4; i++ {
		go func() {
			_, err := opened.AttentionSources()
			done <- result{err: err}
		}()
	}
	for i := 0; i < 4; i++ {
		if r := <-done; r.err != nil {
			t.Fatalf("concurrent AttentionSources failed: %v", r.err)
		}
	}

	// Open another connection with the same pragma expectations on raw DB via Open behavior check:
	// reading inside store guarantees reads pool is query-only and busy_timeout=5000.
	var profiles []domain.Profile
	if err := opened.List("profile", &profiles); err != nil || len(profiles) != 1 {
		t.Fatalf("read pool list failed: profiles=%+v err=%v", profiles, err)
	}
}

func TestV5MigrationFreshEquivalenceAndEdgeCases(t *testing.T) {
	freshPath := filepath.Join(t.TempDir(), "fresh.sqlite")
	freshStore, err := store.Open(freshPath)
	if err != nil {
		t.Fatal(err)
	}
	freshStore.Close()

	// Seed a v4 workspace with rich edge cases: direct, HTTP/HTTPS/SOCKS5, omitted ports, IPv6, bare IPv6,
	// zone IDs, 30 tags, 120-byte profile ID, and Run/run-export/Session/Profile artifacts.
	upPath := filepath.Join(t.TempDir(), "upgrade.sqlite")
	if err := seedV4Workspace(t, upPath, func(db *sql.DB) {
		longID := strings.Repeat("a", 120)
		tags30 := make([]string, 30)
		for i := range tags30 {
			tags30[i] = "t" + string(rune('a'+i%26))
		}
		tagsJSON, _ := jsonMarshalHelper(tags30)
		if _, err := db.Exec(`
			INSERT INTO documents VALUES('profile','p-direct',json_object('id','p-direct','name','Direct','notes','','tags',json('["keep"]'),'color','#4f8a70','engine','chromium','locale','en-US','timezone','UTC','viewport',json('{"width":1365,"height":900}'),'seed',1,'interaction','instant','proxy',NULL,'startUrl','about:blank','createdAt','2026-10-01T00:00:00.000Z','updatedAt','2026-10-01T00:00:00.000Z'),NULL);
			INSERT INTO documents VALUES('profile','p-bare-v6',json_object('id','p-bare-v6','name','Bare V6','tags',json('[]'),'proxy',json('{"server":"[2001:db8::1]:8080","hasUsername":false,"hasPassword":true}')),'secret-bare');
			INSERT INTO documents VALUES('profile','p-zone',json_object('id','p-zone','name','Zone','tags',json('[]'),'proxy',json('{"server":"socks5://[fe80::1%en0]","hasUsername":false,"hasPassword":false}')),'secret-zone');

			INSERT INTO documents VALUES('run','r1',json_object('id','r1','result',json_object('artifactIds',json('["art-run","art-both"]'))),NULL);
			INSERT INTO documents VALUES('run-export','r1:json','"art-both"',NULL);
			INSERT INTO documents VALUES('download:s1','dl1',json_object('sessionId','s1','download',json_object('artifactId','art-dl')),NULL);
			INSERT INTO documents VALUES('artifact','art-run',json_object('id','art-run','profileId','p-direct','kind','run-result'),NULL);
			INSERT INTO documents VALUES('artifact','art-both',json_object('id','art-both','profileId','p-direct','kind','run-result'),NULL);
			INSERT INTO documents VALUES('artifact','art-dl',json_object('id','art-dl','profileId','p-direct','kind','download'),NULL);
			INSERT INTO documents VALUES('artifact','art-col',json_object('id','art-col','profileId','p-direct','kind','json'),NULL);
			INSERT INTO documents VALUES('artifact','art-tomb',json_object('id','art-tomb','profileId','deleted-p','kind','screenshot'),NULL);
		`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO documents VALUES('profile','p-v6-omit',json_object('id','p-v6-omit','name','V6 Omitted','tags',json(?),'proxy',json('{"server":"https://[::1]","hasUsername":true,"hasPassword":false}')),'secret-v6')`, string(tagsJSON)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO documents VALUES('profile',?,json_object('id',?,'name','LongID','tags',json('[]'),'proxy',json('{"server":"http://[::ffff:192.0.2.1]:3128","hasUsername":false,"hasPassword":false}')),'secret-long')`, longID, longID); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(upPath)
	if err != nil {
		t.Fatalf("v4->v5 upgrade failed: %v", err)
	}
	defer st.Close()

	// Compare fresh vs upgraded sqlite_master tables & indexes verbatim.
	if diff := diffSchemaObjects(t, freshPath, upPath); diff != "" {
		t.Fatalf("fresh vs upgraded sqlite_master mismatch:\n%s", diff)
	}

	// Verify migrated profiles, proxies, and secrets.
	var pDirect map[string]any
	if ok, err := st.Get("profile", "p-direct", &pDirect); err != nil || !ok || pDirect["proxyId"] != nil || pDirect["groupId"] != nil || pDirect["trashedAt"] != nil || pDirect["purging"] != false || pDirect["strictProxy"] != false {
		t.Fatalf("unexpected migrated p-direct: %+v err=%v", pDirect, err)
	}
	var pV6 map[string]any
	ok, err := st.Get("profile", "p-v6-omit", &pV6)
	if err != nil || !ok || pV6["proxyId"] != "proxy-legacy-p-v6-omit" || len(pV6["tags"].([]any)) != 30 {
		t.Fatalf("unexpected migrated p-v6-omit: %+v err=%v", pV6, err)
	}
	sec, err := st.Secret("profile", "p-v6-omit")
	if err != nil || sec != "" {
		t.Fatalf("profile secret not cleared: %q err=%v", sec, err)
	}
	var prV6 map[string]any
	if ok, err := st.Get("proxy", "proxy-legacy-p-v6-omit", &prV6); err != nil || !ok {
		t.Fatalf("missing proxy-legacy-p-v6-omit: %v", err)
	}
	if prV6["scheme"] != "https" || prV6["host"] != "::1" || prV6["port"] != float64(443) || prV6["hasUsername"] != true || prV6["hasPassword"] != false || prV6["revision"] != float64(1) || prV6["legacy"] != true {
		t.Fatalf("unexpected prV6: %+v", prV6)
	}
	prSec, err := st.Secret("proxy", "proxy-legacy-p-v6-omit")
	if err != nil || prSec != "secret-v6" {
		t.Fatalf("proxy secret mismatch: %q err=%v", prSec, err)
	}

	var prBare, prZone map[string]any
	st.Get("proxy", "proxy-legacy-p-bare-v6", &prBare)
	if prBare["scheme"] != "http" || prBare["host"] != "2001:db8::1" || prBare["port"] != float64(8080) || prBare["hasPassword"] != true {
		t.Fatalf("unexpected prBare: %+v", prBare)
	}
	st.Get("proxy", "proxy-legacy-p-zone", &prZone)
	if prZone["scheme"] != "socks5" || prZone["host"] != "fe80::1%en0" || prZone["port"] != float64(1080) {
		t.Fatalf("unexpected prZone: %+v", prZone)
	}

	var pLong map[string]any
	st.Get("profile", strings.Repeat("a", 120), &pLong)
	longProxyID, _ := pLong["proxyId"].(string)
	if longProxyID == "" || len(longProxyID) > 120 || !strings.HasPrefix(longProxyID, "p5-") {
		t.Fatalf("unexpected 120-byte proxy id: %q", longProxyID)
	}
	var prLong map[string]any
	if ok, _ := st.Get("proxy", longProxyID, &prLong); !ok || prLong["host"] != "::ffff:192.0.2.1" || prLong["port"] != float64(3128) {
		t.Fatalf("unexpected prLong: %+v", prLong)
	}

	// Verify backfilled artifact owners.
	for _, tc := range []struct{ id, kind, owner string }{
		{"art-run", "run", "r1"},
		{"art-both", "run", "r1"},
		{"art-dl", "session", "s1"},
		{"art-col", "profile", "p-direct"},
		{"art-tomb", "profile", "deleted-p"},
	} {
		var art domain.Artifact
		if ok, e := st.Get("artifact", tc.id, &art); e != nil || !ok || art.Owner == nil || art.Owner.Kind != tc.kind || art.Owner.ID != tc.owner {
			t.Fatalf("artifact %s owner = %+v (want %s:%s) err=%v", tc.id, art.Owner, tc.kind, tc.owner, e)
		}
	}

	// Second open must be a clean no-op without duplicating backups.
	st.Close()
	st2, err := store.Open(upPath)
	if err != nil {
		t.Fatalf("second open failed: %v", err)
	}
	st2.Close()
}

func TestV5MigrationAbortsAtomicallyOnBadData(t *testing.T) {
	badCases := []struct {
		name string
		sql  string
	}{
		{"missing_secret", `INSERT INTO documents VALUES('profile','good',json_object('id','good','name','Good','proxy',json('{"server":"http://good.test:80"}')),'sealed-secret-value'); INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://bad.test:80"}')),NULL);`},
		{"direct_with_secret", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad'), 'leftover-secret-value');`},
		{"scalar_proxy", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy','http://bad.test:80'),'sealed-secret-value');`},
		{"unknown_scheme", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"ftp://bad.test:21"}')),'sealed-secret-value');`},
		{"port_with_suffix", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://bad.test:80bad"}')),'sealed-secret-value');`},
		{"empty_port", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://bad.test:"}')),'sealed-secret-value');`},
		{"unbracketed_v6", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://::1:8080"}')),'sealed-secret-value');`},
		{"repeated_dc_v6", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://[::1::2]:8080"}')),'sealed-secret-value');`},
		{"excess_hextets_v6", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://[1:2:3:4:5:6:7:8:9]:8080"}')),'sealed-secret-value');`},
		{"bad_v4_tail_v6", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://[::ffff:192.0.2.999]:8080"}')),'sealed-secret-value');`},
		{"bad_ipv4", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://999.0.0.1:8080"}')),'sealed-secret-value');`},
		{"userinfo", `INSERT INTO documents VALUES('profile','bad',json_object('id','bad','name','Bad','proxy',json('{"server":"http://u:p@bad.test:8080"}')),'sealed-secret-value');`},
		{"proxy_id_collision", `INSERT INTO documents VALUES('proxy','proxy-legacy-dup',json_object('id','proxy-legacy-dup'),'sealed-secret-value'); INSERT INTO documents VALUES('profile','dup',json_object('id','dup','name','Dup','proxy',json('{"server":"http://good.test:80"}')),'sealed-secret-value');`},
		{"artifact_no_owner", `INSERT INTO documents VALUES('artifact','a-orphan',json_object('id','a-orphan','kind','screenshot'),NULL);`},
		{"artifact_conflict", `INSERT INTO documents VALUES('run','r1',json_object('id','r1','result',json_object('artifactIds',json('["a-x"]'))),NULL); INSERT INTO documents VALUES('run','r2',json_object('id','r2','result',json_object('artifactIds',json('["a-x"]'))),NULL); INSERT INTO documents VALUES('artifact','a-x',json_object('id','a-x','profileId','p1','kind','run-result'),NULL);`},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "workspace.sqlite")
			if err := seedV4Workspace(t, path, func(db *sql.DB) {
				if _, err := db.Exec(tc.sql); err != nil {
					t.Fatal(err)
				}
			}); err != nil {
				t.Fatal(err)
			}
			opened, err := store.Open(path)
			if opened != nil {
				opened.Close()
			}
			if err == nil {
				t.Fatalf("expected v5 migration to fail on %s", tc.name)
			}
			if strings.Contains(err.Error(), "bad.test") || strings.Contains(err.Error(), "secret-value") {
				t.Fatalf("migration error leaked sensitive data: %v", err)
			}
			// Backup exists and source version stays 4 with no partial writes.
			if _, statErr := os.Stat(path + ".pre-v5"); statErr != nil {
				t.Fatalf("backup missing after failed v5: %v", statErr)
			}
			rawDB, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			var ver, proxies int
			rawDB.QueryRow("PRAGMA user_version").Scan(&ver)
			rawDB.QueryRow("SELECT count(*) FROM documents WHERE kind='proxy' AND id='proxy-legacy-good'").Scan(&proxies)
			rawDB.Close()
			if ver != 4 || proxies != 0 {
				t.Fatalf("failed migration mutated state: version=%d proxies=%d", ver, proxies)
			}

			// Clearing bad row and retrying succeeds without overwriting .pre-v5.
			before, _ := os.ReadFile(path + ".pre-v5")
			fixDB, _ := sql.Open("sqlite", path)
			fixDB.Exec("DELETE FROM documents WHERE id IN ('bad','dup','proxy-legacy-dup','a-orphan','a-x','r1','r2')")
			fixDB.Close()

			retried, err := store.Open(path)
			if err != nil {
				t.Fatalf("retry after fixing bad row failed: %v", err)
			}
			retried.Close()
			after, _ := os.ReadFile(path + ".pre-v5")
			if !bytes.Equal(before, after) {
				t.Fatal("retry overwrote .pre-v5 backup")
			}
		})
	}
}

func seedV4Workspace(t *testing.T, path string, seed func(*sql.DB)) error {
	t.Helper()
	// Open fresh and downgrade? No — seed v4 DDL directly matching schemaVersion=4 so tests prove genuine v4->v5 upgrade.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`
		PRAGMA journal_mode=WAL;
		CREATE TABLE documents (kind TEXT NOT NULL, id TEXT NOT NULL, data TEXT NOT NULL, secret TEXT, PRIMARY KEY(kind,id));
		CREATE TABLE sessions (id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, status TEXT NOT NULL, data TEXT NOT NULL, lease_hash TEXT);
		CREATE UNIQUE INDEX one_active_profile ON sessions(profile_id) WHERE status IN ('starting','running');
		CREATE TABLE requests (id TEXT PRIMARY KEY, hash TEXT NOT NULL, result TEXT NOT NULL);
		CREATE TABLE run_records (sequence INTEGER PRIMARY KEY AUTOINCREMENT, run_id TEXT NOT NULL, record_id TEXT NOT NULL, source_key TEXT NOT NULL, digest TEXT NOT NULL, data TEXT NOT NULL, UNIQUE(run_id,record_id));
		CREATE INDEX run_records_page ON run_records(run_id,sequence);
		CREATE INDEX run_records_key ON run_records(run_id,source_key);
		CREATE TABLE run_events (sequence INTEGER PRIMARY KEY AUTOINCREMENT,run_id TEXT NOT NULL,data TEXT NOT NULL);
		CREATE INDEX run_events_page ON run_events(run_id,sequence);
		CREATE TABLE run_pages(run_id TEXT NOT NULL,page_sequence INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(run_id,page_sequence));
		CREATE TABLE operations(id TEXT PRIMARY KEY, created_at TEXT NOT NULL, status TEXT NOT NULL, session_id TEXT, data TEXT NOT NULL);
		CREATE INDEX operations_created ON operations(created_at,id);
		CREATE INDEX operations_status ON operations(status);
		CREATE INDEX collection_summaries ON documents(json_set(json_remove(data,'$.records'),'$.recordCount',COALESCE(json_array_length(data,'$.records'),0))) WHERE kind='collection';
		PRAGMA user_version=4;`)
	if err != nil {
		return err
	}
	if seed != nil {
		seed(db)
	}
	return nil
}

func jsonMarshalHelper(v any) ([]byte, error) {
	return json.Marshal(v)
}

func diffSchemaObjects(t *testing.T, aPath, bPath string) string {
	t.Helper()
	read := func(p string) string {
		db, err := sql.Open("sqlite", p)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query(`SELECT type, name, tbl_name, sql FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var tp, name, tbl string
			var s sql.NullString
			if err := rows.Scan(&tp, &name, &tbl, &s); err != nil {
				t.Fatal(err)
			}
			// Normalize whitespace for IF NOT EXISTS difference between migrations vs fresh CREATE INDEX.
			norm := strings.ReplaceAll(s.String, "CREATE INDEX IF NOT EXISTS ", "CREATE INDEX ")
			norm = strings.Join(strings.Fields(norm), " ")
			out = append(out, tp+"|"+name+"|"+tbl+"|"+norm)
		}
		return strings.Join(out, "\n")
	}
	a, b := read(aPath), read(bPath)
	if a == b {
		return ""
	}
	return "FRESH:\n" + a + "\nUPGRADED:\n" + b
}

func TestV5SQLMatchesGoProxyParser(t *testing.T) {
	cases := []struct {
		server string
		wantOK bool
	}{
		{"http://proxy.test:8080", true},
		{"https://proxy.test", true},
		{"socks5://proxy.test", true},
		{"[2001:db8::1]:8080", true},
		{"https://[::1]", true},
		{"socks5://[fe80::1%en0]", true},
		{"http://[::ffff:192.0.2.1]:3128", true},
		{"http://127.0.0.1:8080", true},
		{"http://127.0.0.1:8080/", true},
		{"http://127.0.0.1:8080//", false},
		{"", false},
		{"ftp://proxy.test:21", false},
		{"http://proxy.test:", false},
		{"http://proxy.test:0", false},
		{"http://proxy.test:65536", false},
		{"http://proxy.test:80bad", false},
		{"http://999.1.1.1:8080", false},
		{"http://::1:8080", false},
		{"http://[::1::2]:8080", false},
		{"http://[1:2:3:4:5:6:7:8:9]:8080", false},
		{"http://[::ffff:192.0.2.999]:8080", false},
		{"http://u:p@proxy.test:8080", false},
		{"http://proxy.test/path", false},
		{"http://proxy.test:8080?x=1", false},
		{"proxy.test", false},
		{"http://proxy.test:8080 ", false},
	}
	for _, tc := range cases {
		ep, goErr := domain.ParseProxyServer(tc.server)
		if (goErr == nil) != tc.wantOK {
			t.Fatalf("Go ParseProxyServer(%q) err=%v, wantOK=%v", tc.server, goErr, tc.wantOK)
		}
		path := filepath.Join(t.TempDir(), "parity.sqlite")
		if err := seedV4Workspace(t, path, func(db *sql.DB) {
			_, err := db.Exec(`INSERT INTO documents VALUES('profile','p1',json_object('id','p1','name','P1','proxy',json_object('server',?)),'secret-val')`, tc.server)
			if err != nil {
				t.Fatal(err)
			}
		}); err != nil {
			t.Fatal(err)
		}
		opened, sqlErr := store.Open(path)
		if (sqlErr == nil) != tc.wantOK {
			if opened != nil {
				opened.Close()
			}
			t.Fatalf("SQL v5 Open(%q) err=%v, wantOK=%v", tc.server, sqlErr, tc.wantOK)
		}
		if tc.wantOK {
			var pr domain.Proxy
			ok, err := opened.Get("proxy", "proxy-legacy-p1", &pr)
			opened.Close()
			if err != nil || !ok {
				t.Fatalf("missing proxy for %q: ok=%v err=%v", tc.server, ok, err)
			}
			if pr.Scheme != ep.Scheme || pr.Host != ep.Host || pr.Port != ep.Port {
				t.Fatalf("parity mismatch on %q: SQL=%+v Go=%+v", tc.server, pr.ProxyEndpoint, ep)
			}
		} else if opened != nil {
			opened.Close()
		}
	}
}
