package taskstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/jsonio"
	"github.com/future-props-lab/fpl-kit/lifecycle"
	"github.com/future-props-lab/fpl-kit/sqlite"
)

const legacySchema = `CREATE TABLE configs (id TEXT PRIMARY KEY, revision INTEGER NOT NULL, value TEXT NOT NULL);
CREATE TABLE tasks (id TEXT PRIMARY KEY, scope TEXT NOT NULL, request_id TEXT NOT NULL, fingerprint TEXT NOT NULL, status TEXT NOT NULL, value TEXT NOT NULL, UNIQUE(scope,request_id));
CREATE TABLE resources (id TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE events (seq INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL, kind TEXT NOT NULL, value TEXT NOT NULL, created REAL NOT NULL);
PRAGMA user_version=1;`

type Store struct {
	root      string
	outcomeMu sync.Mutex
	db        *sql.DB
	lock      *lifecycle.Lock
	now       func() time.Time
}
type Task struct {
	ID                string                `json:"id"`
	Request           Request               `json:"request"`
	Connection        json.RawMessage       `json:"connection"`
	Status            string                `json:"status"`
	Progress          int                   `json:"progress"`
	Text              string                `json:"text"`
	Result            json.RawMessage       `json:"result"`
	Error             *TaskError            `json:"error"`
	ProviderTaskID    string                `json:"provider_task_id"`
	ResultURL         string                `json:"result_url"`
	CreatedAt         float64               `json:"created_at"`
	UpdatedAt         float64               `json:"updated_at"`
	ExecutionProtocol int                   `json:"execution_protocol,omitempty"`
	CredentialID      string                `json:"go_credential_id,omitempty"`
	Outcome           *protocol.TaskOutcome `json:"execution_outcome,omitempty"`
	extra             map[string]json.RawMessage
}
type TaskError = protocol.TaskError
type Event struct {
	Sequence  int64           `json:"seq"`
	Kind      string          `json:"kind"`
	Value     json.RawMessage `json:"value"`
	CreatedAt float64         `json:"created_at"`
}
type Config struct {
	Revision int64           `json:"revision"`
	Value    json.RawMessage `json:"value"`
}

func open(ctx context.Context, root string, initialize bool) (*Store, error) {
	lock, err := lifecycle.AcquireNamed(root, "worker.lock")
	if err != nil {
		return nil, err
	}
	var db *sql.DB
	if initialize {
		db, err = sqlite.Create(ctx, filepath.Join(root, "core.sqlite3"))
	} else {
		db, err = sqlite.Open(ctx, filepath.Join(root, "core.sqlite3"), false)
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	if initialize {
		err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, legacySchema); return err })
	}
	if err == nil {
		var version int
		err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
		if err == nil && version != 1 {
			err = fmt.Errorf("运行数据版本与当前 Core 不匹配")
		}
	}
	if err != nil {
		db.Close()
		lock.Close()
		return nil, err
	}
	return &Store{db: db, lock: lock, root: root, now: time.Now}, nil
}
func Open(ctx context.Context, root string) (*Store, error)       { return open(ctx, root, false) }
func Initialize(ctx context.Context, root string) (*Store, error) { return open(ctx, root, true) }
func (s *Store) Close() error {
	err := s.db.Close()
	other := s.lock.Close()
	if err != nil {
		return err
	}
	return other
}
func (s *Store) timestamp() float64 { return float64(s.now().UnixNano()) / 1e9 }
func newID() (string, error) {
	v := make([]byte, 16)
	if _, err := rand.Read(v); err != nil {
		return "", err
	}
	v[6] = (v[6] & 15) | 64
	v[8] = (v[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", v[:4], v[4:6], v[6:8], v[8:10], v[10:]), nil
}

func readConfig(ctx context.Context, tx interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, key string, initial json.RawMessage) (Config, error) {
	var value Config
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT revision,value FROM configs WHERE id=?", key).Scan(&value.Revision, &raw)
	if err == sql.ErrNoRows {
		return Config{Value: initial}, nil
	}
	if err != nil {
		return value, err
	}
	value.Value = json.RawMessage(raw)
	return value, nil
}
func (s *Store) Config(ctx context.Context, key string, initial json.RawMessage) (Config, error) {
	return readConfig(ctx, s.db, key, initial)
}
func (s *Store) SaveConfig(ctx context.Context, key string, value json.RawMessage, expected int64) (Config, error) {
	if !json.Valid(value) {
		return Config{}, fault.New(422, "validation", "配置 JSON 无效")
	}
	var saved Config
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := readConfig(ctx, tx, key, json.RawMessage(`{}`))
		if err != nil {
			return err
		}
		if expected != current.Revision {
			data, _ := json.Marshal(current)
			return &fault.Error{Status: 409, Code: "revision_conflict", Detail: "配置已更新，请刷新后保存", Current: data}
		}
		saved = Config{Revision: expected + 1, Value: value}
		_, err = tx.ExecContext(ctx, "INSERT INTO configs VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,value=excluded.value", key, saved.Revision, string(value))
		return err
	})
	return saved, err
}

func (s *Store) Admit(ctx context.Context, r Request, connection json.RawMessage) (Task, bool, error) {
	return s.AdmitResolved(ctx, r, r, connection)
}

// AdmitResolved retains the caller's original fingerprint while storing resolved execution inputs.
func (s *Store) AdmitResolved(ctx context.Context, original, r Request, connection json.RawMessage) (Task, bool, error) {
	if err := original.Normalize(); err != nil {
		return Task{}, false, err
	}
	if err := r.Normalize(); err != nil {
		return Task{}, false, err
	}
	if original.ApplicationID != r.ApplicationID || original.SessionID != r.SessionID || original.RequestID != r.RequestID {
		return Task{}, false, fault.New(422, "validation", "任务执行范围不能改变")
	}
	fp, err := fingerprint(original)
	if err != nil {
		return Task{}, false, err
	}
	scope, err := legacyJSON([]string{r.ApplicationID, r.SessionID})
	if err != nil {
		return Task{}, false, err
	}
	var result Task
	created := false
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var prior, raw string
		err := tx.QueryRowContext(ctx, "SELECT fingerprint,value FROM tasks WHERE scope=? AND request_id=?", string(scope), r.RequestID).Scan(&prior, &raw)
		if err == nil {
			if prior != fp {
				return fault.New(409, "idempotency_conflict", "请求编号已用于其他输入")
			}
			return json.Unmarshal([]byte(raw), &result)
		}
		if err != sql.ErrNoRows {
			return err
		}
		gate, err := readConfig(ctx, tx, "lifecycle:"+r.ApplicationID, json.RawMessage(`{}`))
		if err != nil {
			return err
		}
		var state struct {
			Paused bool `json:"paused"`
		}
		if err := json.Unmarshal(gate.Value, &state); err != nil {
			return err
		}
		if state.Paused {
			return fault.New(409, "application_stopping", "应用正在停止，请稍后重试")
		}
		id, err := newID()
		if err != nil {
			return err
		}
		if len(connection) == 0 {
			connection = json.RawMessage(`{}`)
		}
		result = Task{ID: id, Request: r, Connection: connection, Status: "queued", CreatedAt: s.timestamp(), UpdatedAt: s.timestamp(), ExecutionProtocol: 2, CredentialID: Credential(ctx)}
		data, err := jsonio.Bytes(result)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO tasks VALUES(?,?,?,?,?,?)", id, string(scope), r.RequestID, fp, "queued", string(data))
		if err == nil {
			created = true
		}
		return err
	})
	return result, created, err
}
func taskFrom(row *sql.Row) (Task, error) {
	var raw string
	var task Task
	err := row.Scan(&raw)
	if err == sql.ErrNoRows {
		return task, fault.New(404, "not_found", "任务不存在")
	}
	if err != nil {
		return task, err
	}
	err = json.Unmarshal([]byte(raw), &task)
	return task, err
}
func (s *Store) Task(ctx context.Context, id string) (Task, error) {
	return taskFrom(s.db.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", id))
}
func (s *Store) Find(ctx context.Context, app, session, requestID string) (Task, error) {
	scope, _ := legacyJSON([]string{app, session})
	return taskFrom(s.db.QueryRowContext(ctx, "SELECT value FROM tasks WHERE scope=? AND request_id=?", string(scope), requestID))
}
func (s *Store) Tasks(ctx context.Context, active bool) ([]Task, error) {
	query := "SELECT value FROM tasks ORDER BY rowid DESC LIMIT 500"
	if active {
		query = "SELECT value FROM tasks WHERE status NOT IN ('completed','failed','cancelled','interrupted') ORDER BY rowid"
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Task{}
	for rows.Next() {
		var raw string
		var t Task
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &t); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, rows.Err()
}

func (s *Store) Transition(ctx context.Context, id, expected string, mutate func(*Task) error) (Task, error) {
	var task Task
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		task, err = taskFrom(tx.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", id))
		if err != nil {
			return err
		}
		if task.Status != expected {
			return fault.New(409, "revision_conflict", "任务状态已更新")
		}
		previous := task.Status
		originalID, originalConnection := task.ID, string(task.Connection)
		originalCredential, originalProtocol := task.CredentialID, task.ExecutionProtocol
		originalOutcome, err := json.Marshal(task.Outcome)
		if err != nil {
			return err
		}
		before, err := fingerprint(task.Request)
		if err != nil {
			return err
		}
		if err := mutate(&task); err != nil {
			return err
		}
		after, err := fingerprint(task.Request)
		if err != nil {
			return err
		}
		changedOutcome, err := json.Marshal(task.Outcome)
		if err != nil {
			return err
		}
		if task.ID != originalID || before != after || string(task.Connection) != originalConnection || task.CredentialID != originalCredential || task.ExecutionProtocol != originalProtocol || string(originalOutcome) != string(changedOutcome) || task.Progress < 0 || task.Progress > 100 {
			return fault.New(422, "invalid_transition", "任务身份、输入与连接快照不能改变")
		}
		switch task.Status {
		case "queued", "running", "processing", "completed", "failed", "cancelled", "recoverable", "interrupted":
		default:
			return fault.New(422, "invalid_transition", "任务状态无效")
		}
		if previous == "queued" && (task.Status == "running" || task.Status == "processing") {
			gate, err := readConfig(ctx, tx, "lifecycle:"+task.Request.ApplicationID, json.RawMessage(`{}`))
			if err != nil {
				return err
			}
			var state struct {
				Paused bool `json:"paused"`
			}
			if err := json.Unmarshal(gate.Value, &state); err != nil {
				return err
			}
			if state.Paused {
				return fault.New(409, "application_stopping", "应用正在停止，请稍后重试")
			}
		}
		task.UpdatedAt = s.timestamp()
		raw, err := jsonio.Bytes(task)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE tasks SET status=?,value=? WHERE id=? AND status=?", task.Status, string(raw), id, expected); err != nil {
			return err
		}
		if previous != task.Status {
			value, _ := json.Marshal(map[string]string{"status": task.Status})
			_, err = tx.ExecContext(ctx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", id, "task_status", string(value), s.timestamp())
		}
		return err
	})
	return task, err
}
func (s *Store) Event(ctx context.Context, id, kind string, value json.RawMessage) error {
	if !json.Valid(value) {
		return fault.New(422, "validation", "事件 JSON 无效")
	}
	result, err := s.db.ExecContext(ctx, "INSERT INTO events(task_id,kind,value,created) SELECT id,?,?,? FROM tasks WHERE id=?", kind, string(value), s.timestamp(), id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return fault.New(404, "not_found", "任务不存在")
	}
	return err
}
func (s *Store) Events(ctx context.Context, id string, after int64) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT seq,kind,value,created FROM events WHERE task_id=? AND seq>? ORDER BY seq LIMIT 500", id, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Event{}
	for rows.Next() {
		var e Event
		var value string
		if err := rows.Scan(&e.Sequence, &e.Kind, &value, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Value = json.RawMessage(value)
		result = append(result, e)
	}
	return result, rows.Err()
}
