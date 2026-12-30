package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	KBActive   = "active"
	KBDisabled = "disabled"

	IndexBuilding = "building"
	IndexReady    = "ready"
	IndexFailed   = "failed"
	IndexPending  = "pending"

	ToolEnabled  = "enabled"
	ToolDisabled = "disabled"

	AgentActive   = "active"
	AgentInactive = "inactive"
)

type KnowledgeBase struct {
	ID             int64  `json:"id"`
	TenantID       int64  `json:"tenant_id"`
	TenantName     string `json:"tenant_name,omitempty"`
	Name           string `json:"name"`
	PublicModel    string `json:"public_model"`
	EmbeddingModel string `json:"embedding_model"`
	SystemPrompt   string `json:"system_prompt,omitempty"`
	// StoredSystemPrompt is the legacy column, used when no production version exists.
	StoredSystemPrompt string    `json:"-"`
	PromptVersionID    int64     `json:"prompt_version_id,omitempty"`
	Status             string    `json:"status"`
	IndexStatus        string    `json:"index_status"`
	CollectionRef      string    `json:"collection_ref"`
	DocCount           int       `json:"doc_count"`
	ChunkCount         int       `json:"chunk_count"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type KBDocument struct {
	ID           int64     `json:"id"`
	KBID         int64     `json:"kb_id"`
	TenantID     int64     `json:"tenant_id"`
	Filename     string    `json:"filename"`
	ObjectKey    string    `json:"object_key"`
	ContentType  string    `json:"content_type,omitempty"`
	ByteSize     int64     `json:"byte_size"`
	IndexStatus  string    `json:"index_status"`
	ChunkCount   int       `json:"chunk_count"`
	ErrorMessage string    `json:"error_message,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type KBChunk struct {
	ID            int64
	TenantID      int64
	KBID          int64
	DocumentID    int64
	CollectionRef string
	ChunkIndex    int
	Content       string
	Embedding     []byte
}

type Tool struct {
	ID         int64           `json:"id"`
	Name       string          `json:"name"`
	SchemaJSON json.RawMessage `json:"schema_json"`
	Status     string          `json:"status"`
	Enabled    *bool           `json:"enabled,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

type AgentDef struct {
	ID           int64           `json:"id"`
	TenantID     int64           `json:"tenant_id"`
	TenantName   string          `json:"tenant_name,omitempty"`
	Name         string          `json:"name"`
	PublicModel  string          `json:"public_model"`
	MaxSteps     int             `json:"max_steps"`
	ToolNames    []string        `json:"tool_names"`
	WorkflowJSON json.RawMessage `json:"workflow_json,omitempty"`
	SystemPrompt string          `json:"system_prompt,omitempty"`
	// StoredSystemPrompt is the system_prompt still sitting in workflow_json.
	StoredSystemPrompt string    `json:"-"`
	PromptVersionID    int64     `json:"prompt_version_id,omitempty"`
	Status             string    `json:"status"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (s *Store) SeedAI() error {
	builtins := []struct {
		name   string
		schema string
	}{
		{"time_now", `{"type":"object","name":"time_now","description":"返回当前 UTC 时间。只读。","properties":{},"additionalProperties":false}`},
		{"echo", `{"type":"object","name":"echo","description":"原样返回 text。只读。","properties":{"text":{"type":"string"}},"required":["text"],"additionalProperties":false}`},
		{"kb_search", `{"type":"object","name":"kb_search","description":"在当前租户知识库中检索相关片段。只读。","properties":{"query":{"type":"string"},"kb_id":{"type":"integer"}},"required":["query"],"additionalProperties":false}`},
	}
	for _, t := range builtins {
		if _, err := s.DB.Exec(`INSERT IGNORE INTO tool (name, schema_json, status) VALUES (?, CAST(? AS JSON), 'enabled')`, t.name, t.schema); err != nil {
			return err
		}
	}
	return nil
}

func CollectionRef(tenantID, kbID int64) string {
	return fmt.Sprintf("t%d_kb%d", tenantID, kbID)
}

const kbSelect = `
		k.id, k.tenant_id, IFNULL(t.name,''), k.name, IFNULL(k.public_model,''), k.embedding_model,
		IFNULL(k.system_prompt,''), k.status, k.index_status, k.collection_ref, k.doc_count, k.chunk_count,
		k.created_at, k.updated_at, IFNULL(pv.id, 0), IFNULL(pv.body, '')`

const kbFrom = `
		FROM knowledge_base k
		LEFT JOIN tenant t ON t.id = k.tenant_id
		LEFT JOIN prompt_label pl ON pl.object_type = 'knowledge_base' AND pl.object_id = k.id AND pl.label = 'production'
		LEFT JOIN prompt_version pv ON pv.id = pl.version_id`

func (s *Store) ListKnowledgeBases(tenantID int64) ([]KnowledgeBase, error) {
	q := `SELECT ` + kbSelect + kbFrom
	args := []any{}
	if tenantID > 0 {
		q += ` WHERE k.tenant_id = ?`
		args = append(args, tenantID)
	}
	q += ` ORDER BY k.id DESC`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]KnowledgeBase, 0)
	for rows.Next() {
		k, err := scanKB(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) GetKnowledgeBase(id int64) (KnowledgeBase, error) {
	row := s.DB.QueryRow(`SELECT `+kbSelect+kbFrom+`
		WHERE k.id = ?`, id)
	return scanKB(row)
}

func (s *Store) GetKnowledgeBaseByModel(tenantID int64, publicModel string) (KnowledgeBase, error) {
	publicModel = strings.TrimSpace(publicModel)
	if publicModel == "" {
		return KnowledgeBase{}, sql.ErrNoRows
	}
	row := s.DB.QueryRow(`SELECT `+kbSelect+kbFrom+`
		WHERE k.public_model = ? AND k.tenant_id = ? AND k.status = 'active'`, publicModel, tenantID)
	return scanKB(row)
}

func (s *Store) GetActiveKnowledgeBase(id, tenantID int64) (KnowledgeBase, error) {
	kb, err := s.GetKnowledgeBase(id)
	if err != nil {
		return KnowledgeBase{}, err
	}
	if kb.Status != KBActive {
		return KnowledgeBase{}, sql.ErrNoRows
	}
	if tenantID <= 0 || kb.TenantID != tenantID {
		return KnowledgeBase{}, sql.ErrNoRows
	}
	return kb, nil
}

func (s *Store) CreateKnowledgeBase(k KnowledgeBase) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO knowledge_base (tenant_id, name, public_model, embedding_model, system_prompt, status, index_status, collection_ref)
		VALUES (?, ?, ?, ?, ?, ?, 'building', ?)`,
		k.TenantID, k.Name, nullIfEmpty(k.PublicModel), k.EmbeddingModel, nullIfEmpty(k.SystemPrompt), k.Status, k.CollectionRef)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(k.CollectionRef) == "" {
		ref := CollectionRef(k.TenantID, id)
		if _, err := s.DB.Exec(`UPDATE knowledge_base SET collection_ref = ? WHERE id = ?`, ref, id); err != nil {
			return id, err
		}
	}
	return id, nil
}

func (s *Store) UpdateKnowledgeBase(k KnowledgeBase) error {
	res, err := s.DB.Exec(`
		UPDATE knowledge_base
		SET name = ?, public_model = ?, embedding_model = ?, system_prompt = ?, status = ?,
		    updated_at = CURRENT_TIMESTAMP(3)
		WHERE id = ?`,
		k.Name, nullIfEmpty(k.PublicModel), k.EmbeddingModel, nullIfEmpty(k.SystemPrompt), k.Status, k.ID)
	if err != nil {
		return err
	}
	// A prompt publish keeps the legacy column, so MySQL can report zero
	// changed rows for a row that is still there. Only a missing id is an error.
	return unchangedRow(s, res, `SELECT 1 FROM knowledge_base WHERE id = ?`, k.ID)
}

func (s *Store) DeleteKnowledgeBase(id int64) error {
	if err := s.DeletePromptVersions(PromptObjectKB, id); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM kb_chunk WHERE kb_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM kb_document WHERE kb_id = ?`, id); err != nil {
		return err
	}
	res, err := s.DB.Exec(`DELETE FROM knowledge_base WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) RefreshKBCounts(kbID int64) error {
	_, err := s.DB.Exec(`
		UPDATE knowledge_base k
		SET doc_count = (SELECT COUNT(*) FROM kb_document d WHERE d.kb_id = k.id),
		    chunk_count = (SELECT COUNT(*) FROM kb_chunk c WHERE c.kb_id = k.id),
		    index_status = CASE
		      WHEN (SELECT COUNT(*) FROM kb_document d WHERE d.kb_id = k.id) = 0 THEN 'building'
		      WHEN (SELECT COUNT(*) FROM kb_document d WHERE d.kb_id = k.id AND d.index_status = 'failed') > 0
		           AND (SELECT COUNT(*) FROM kb_document d WHERE d.kb_id = k.id AND d.index_status = 'ready') = 0 THEN 'failed'
		      WHEN (SELECT COUNT(*) FROM kb_document d WHERE d.kb_id = k.id AND d.index_status IN ('pending','building')) > 0 THEN 'building'
		      ELSE 'ready'
		    END
		WHERE k.id = ?`, kbID)
	return err
}

func (s *Store) ListKBDocuments(kbID int64) ([]KBDocument, error) {
	rows, err := s.DB.Query(`
		SELECT id, kb_id, tenant_id, filename, object_key, IFNULL(content_type,''), byte_size,
		       index_status, chunk_count, IFNULL(error_message,''), created_at, updated_at
		FROM kb_document WHERE kb_id = ? ORDER BY id DESC`, kbID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]KBDocument, 0)
	for rows.Next() {
		var d KBDocument
		if err := rows.Scan(&d.ID, &d.KBID, &d.TenantID, &d.Filename, &d.ObjectKey, &d.ContentType, &d.ByteSize,
			&d.IndexStatus, &d.ChunkCount, &d.ErrorMessage, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) GetKBDocument(id int64) (KBDocument, error) {
	row := s.DB.QueryRow(`
		SELECT id, kb_id, tenant_id, filename, object_key, IFNULL(content_type,''), byte_size,
		       index_status, chunk_count, IFNULL(error_message,''), created_at, updated_at
		FROM kb_document WHERE id = ?`, id)
	var d KBDocument
	err := row.Scan(&d.ID, &d.KBID, &d.TenantID, &d.Filename, &d.ObjectKey, &d.ContentType, &d.ByteSize,
		&d.IndexStatus, &d.ChunkCount, &d.ErrorMessage, &d.CreatedAt, &d.UpdatedAt)
	return d, err
}

func (s *Store) CreateKBDocument(d KBDocument) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO kb_document (kb_id, tenant_id, filename, object_key, content_type, byte_size, index_status)
		VALUES (?, ?, ?, ?, ?, ?, 'pending')`,
		d.KBID, d.TenantID, d.Filename, d.ObjectKey, nullIfEmpty(d.ContentType), d.ByteSize)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateKBDocumentIndex(id int64, status string, chunks int, errMsg string) error {
	_, err := s.DB.Exec(`
		UPDATE kb_document SET index_status = ?, chunk_count = ?, error_message = ? WHERE id = ?`,
		status, chunks, nullIfEmpty(clipRunes(errMsg, 500)), id)
	return err
}

func clipRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}

func (s *Store) DeleteKBDocument(id int64) (KBDocument, error) {
	d, err := s.GetKBDocument(id)
	if err != nil {
		return KBDocument{}, err
	}
	if _, err := s.DB.Exec(`DELETE FROM kb_chunk WHERE document_id = ?`, id); err != nil {
		return KBDocument{}, err
	}
	if _, err := s.DB.Exec(`DELETE FROM kb_document WHERE id = ?`, id); err != nil {
		return KBDocument{}, err
	}
	return d, nil
}

func (s *Store) ReplaceDocumentChunks(doc KBDocument, chunks []KBChunk) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM kb_chunk WHERE document_id = ?`, doc.ID); err != nil {
		return err
	}
	for _, ch := range chunks {
		if _, err := tx.Exec(`
			INSERT INTO kb_chunk (tenant_id, kb_id, document_id, collection_ref, chunk_index, content, embedding)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			doc.TenantID, doc.KBID, doc.ID, ch.CollectionRef, ch.ChunkIndex, ch.Content, ch.Embedding); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListChunksByCollection(collectionRef string) ([]KBChunk, error) {
	rows, err := s.DB.Query(`
		SELECT id, tenant_id, kb_id, document_id, collection_ref, chunk_index, content, embedding
		FROM kb_chunk WHERE collection_ref = ? ORDER BY document_id, chunk_index`, collectionRef)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]KBChunk, 0)
	for rows.Next() {
		var c KBChunk
		if err := rows.Scan(&c.ID, &c.TenantID, &c.KBID, &c.DocumentID, &c.CollectionRef, &c.ChunkIndex, &c.Content, &c.Embedding); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListTools(tenantID int64) ([]Tool, error) {
	rows, err := s.DB.Query(`
		SELECT t.id, t.name, t.schema_json, t.status, t.created_at, t.updated_at,
		       tt.status
		FROM tool t
		LEFT JOIN tenant_tool tt ON tt.tool_id = t.id AND tt.tenant_id = ?
		ORDER BY t.id ASC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Tool, 0)
	for rows.Next() {
		var t Tool
		var bind sql.NullString
		if err := rows.Scan(&t.ID, &t.Name, &t.SchemaJSON, &t.Status, &t.CreatedAt, &t.UpdatedAt, &bind); err != nil {
			return nil, err
		}
		en := t.Status == ToolEnabled
		if bind.Valid {
			en = bind.String == ToolEnabled && t.Status == ToolEnabled
		}
		t.Enabled = &en
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetTool(id int64) (Tool, error) {
	row := s.DB.QueryRow(`SELECT id, name, schema_json, status, created_at, updated_at FROM tool WHERE id = ?`, id)
	var t Tool
	err := row.Scan(&t.ID, &t.Name, &t.SchemaJSON, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func (s *Store) GetToolByName(name string) (Tool, error) {
	row := s.DB.QueryRow(`SELECT id, name, schema_json, status, created_at, updated_at FROM tool WHERE name = ?`, strings.TrimSpace(name))
	var t Tool
	err := row.Scan(&t.ID, &t.Name, &t.SchemaJSON, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func (s *Store) CreateTool(t Tool) (int64, error) {
	res, err := s.DB.Exec(`INSERT INTO tool (name, schema_json, status) VALUES (?, CAST(? AS JSON), ?)`,
		t.Name, string(t.SchemaJSON), t.Status)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateTool(t Tool) error {
	res, err := s.DB.Exec(`UPDATE tool SET name = ?, schema_json = CAST(? AS JSON), status = ? WHERE id = ?`,
		t.Name, string(t.SchemaJSON), t.Status, t.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) SetTenantTool(tenantID, toolID int64, status string) error {
	_, err := s.DB.Exec(`
		INSERT INTO tenant_tool (tenant_id, tool_id, status) VALUES (?, ?, ?)
		ON DUPLICATE KEY UPDATE status = VALUES(status)`, tenantID, toolID, status)
	return err
}

func (s *Store) ToolEnabledForTenant(tenantID int64, name string) (Tool, bool, error) {
	t, err := s.GetToolByName(name)
	if err != nil {
		return Tool{}, false, err
	}
	if t.Status != ToolEnabled {
		return t, false, nil
	}
	var bind sql.NullString
	err = s.DB.QueryRow(`SELECT status FROM tenant_tool WHERE tenant_id = ? AND tool_id = ?`, tenantID, t.ID).Scan(&bind)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return t, false, err
	}
	if bind.Valid && bind.String != ToolEnabled {
		return t, false, nil
	}
	return t, true, nil
}

const agentSelect = `
		a.id, a.tenant_id, IFNULL(t.name,''), a.name, a.public_model, a.max_steps,
		a.tool_names, a.workflow_json, a.status, a.created_at, a.updated_at,
		IFNULL(pv.id, 0), IFNULL(pv.body, '')`

const agentFrom = `
		FROM agent_def a
		LEFT JOIN tenant t ON t.id = a.tenant_id
		LEFT JOIN prompt_label pl ON pl.object_type = 'agent' AND pl.object_id = a.id AND pl.label = 'production'
		LEFT JOIN prompt_version pv ON pv.id = pl.version_id`

func (s *Store) ListAgentDefs(tenantID int64) ([]AgentDef, error) {
	q := `SELECT ` + agentSelect + agentFrom
	args := []any{}
	if tenantID > 0 {
		q += ` WHERE a.tenant_id = ?`
		args = append(args, tenantID)
	}
	q += ` ORDER BY a.id DESC`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentDef, 0)
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAgentDef(id int64) (AgentDef, error) {
	row := s.DB.QueryRow(`SELECT `+agentSelect+agentFrom+`
		WHERE a.id = ?`, id)
	return scanAgent(row)
}

func (s *Store) GetAgentDefByModel(tenantID int64, publicModel string) (AgentDef, error) {
	row := s.DB.QueryRow(`SELECT `+agentSelect+agentFrom+`
		WHERE a.public_model = ? AND a.tenant_id = ? AND a.status = 'active'`, strings.TrimSpace(publicModel), tenantID)
	return scanAgent(row)
}

func (s *Store) CreateAgentDef(a AgentDef) (int64, error) {
	tools, _ := json.Marshal(a.ToolNames)
	if a.ToolNames == nil {
		tools = []byte("[]")
	}
	res, err := s.DB.Exec(`
		INSERT INTO agent_def (tenant_id, name, public_model, max_steps, tool_names, workflow_json, status)
		VALUES (?, ?, ?, ?, CAST(? AS JSON), CAST(? AS JSON), ?)`,
		a.TenantID, a.Name, a.PublicModel, a.MaxSteps, string(tools), jsonOrNull(a.WorkflowJSON), a.Status)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateAgentDef(a AgentDef) error {
	tools, _ := json.Marshal(a.ToolNames)
	if a.ToolNames == nil {
		tools = []byte("[]")
	}
	res, err := s.DB.Exec(`
		UPDATE agent_def
		SET name = ?, public_model = ?, max_steps = ?, tool_names = CAST(? AS JSON),
		    workflow_json = CAST(? AS JSON), status = ?, updated_at = CURRENT_TIMESTAMP(3)
		WHERE id = ?`,
		a.Name, a.PublicModel, a.MaxSteps, string(tools), jsonOrNull(a.WorkflowJSON), a.Status, a.ID)
	if err != nil {
		return err
	}
	return unchangedRow(s, res, `SELECT 1 FROM agent_def WHERE id = ?`, a.ID)
}

func (s *Store) DeleteAgentDef(id int64) error {
	if err := s.DeletePromptVersions(PromptObjectAgent, id); err != nil {
		return err
	}
	res, err := s.DB.Exec(`DELETE FROM agent_def WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type agentScanner interface {
	Scan(dest ...any) error
}

func scanAgent(sc agentScanner) (AgentDef, error) {
	var a AgentDef
	var tools, wf []byte
	var versionID int64
	var versionBody string
	err := sc.Scan(&a.ID, &a.TenantID, &a.TenantName, &a.Name, &a.PublicModel, &a.MaxSteps, &tools, &wf, &a.Status, &a.CreatedAt, &a.UpdatedAt, &versionID, &versionBody)
	if err != nil {
		return AgentDef{}, err
	}
	a.ToolNames = []string{}
	if len(tools) > 0 {
		_ = json.Unmarshal(tools, &a.ToolNames)
	}
	if len(wf) > 0 && string(wf) != "null" {
		a.WorkflowJSON = json.RawMessage(wf)
		var obj struct {
			SystemPrompt string `json:"system_prompt"`
		}
		if json.Unmarshal(wf, &obj) == nil {
			a.StoredSystemPrompt = strings.TrimSpace(obj.SystemPrompt)
		}
	}
	return applyAgentPrompt(a, versionID, versionBody), nil
}

type kbScanner interface {
	Scan(dest ...any) error
}

func scanKB(sc kbScanner) (KnowledgeBase, error) {
	var k KnowledgeBase
	var stored string
	var versionID int64
	var versionBody string
	err := sc.Scan(&k.ID, &k.TenantID, &k.TenantName, &k.Name, &k.PublicModel, &k.EmbeddingModel, &stored,
		&k.Status, &k.IndexStatus, &k.CollectionRef, &k.DocCount, &k.ChunkCount, &k.CreatedAt, &k.UpdatedAt,
		&versionID, &versionBody)
	if err != nil {
		return KnowledgeBase{}, err
	}
	k.StoredSystemPrompt = strings.TrimSpace(stored)
	body := strings.TrimSpace(versionBody)
	if versionID > 0 && body != "" {
		k.SystemPrompt = body
		k.PromptVersionID = versionID
	} else {
		k.SystemPrompt = k.StoredSystemPrompt
	}
	return k, nil
}

func applyAgentPrompt(a AgentDef, versionID int64, versionBody string) AgentDef {
	body := strings.TrimSpace(versionBody)
	if versionID > 0 && body != "" {
		a.SystemPrompt = body
		a.PromptVersionID = versionID
		return a
	}
	a.SystemPrompt = a.StoredSystemPrompt
	return a
}

// unchangedRow accepts an update that matched a row but changed nothing.
// MySQL counts changed rows. Publishing a prompt keeps the legacy column,
// so a save that only adds a version would otherwise look like a missing id.
func unchangedRow(s *Store, res sql.Result, existsSQL string, id int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var one int
	return s.DB.QueryRow(existsSQL, id).Scan(&one)
}

func jsonOrNull(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return string(raw)
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}
