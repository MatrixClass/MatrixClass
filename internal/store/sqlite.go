package store

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"nexlab/internal/core"
)

// TeacherSettings holds persisted Teacher Console preferences and classroom policy.
type TeacherSettings struct {
	Channel            string
	AuthUsername       string
	AuthPasswordHash   string
	UseMulticast       bool
	FingerprintEnabled bool
	DisableUpdateCheck bool
	UpdatePrefix       string
	UpdateProxy        string
	Dark               bool
	CollectSaveDir     string
	MonitorFPS         float64
	MonitorQual        float64
	SpeakerVolume      float64
	MicVolume          float64
	SpeakerMuted       bool
	MicMuted           bool
	PolicyMode         string
	BlockedApps        string
	AllowedApps        string
	BlockedSites       string
	Roster             string
	Classes            string
	// 网络参数（参考极域的「网络」选项页）
	BindAddr       string
	OfflineTimeout int // 网络许可时间，秒
	MaxRateKBps    int // 最大传输速率
	McastChunk     int // 最大数据包大小，字节
	BroadcastFPS   int // 屏幕广播帧速率
	BroadcastQual  int // 屏幕广播图片质量
	LockMessage        string
	// LockOnDisconnect is the optional teacher policy that locks a student
	// screen once it has not heard from the teacher for LockOnDisconnectAfter
	// seconds, unlocking automatically when the connection returns.
	LockOnDisconnect      bool
	LockOnDisconnectAfter int
	// VerifySignatures requires whitelisted processes to be Authenticode-signed.
	VerifySignatures bool
	// RestartOnGiveUp tells the embedded student watchdog (matrixclass-student -watchdog / -service run) to keep
	// retrying slowly instead of exiting once the restart budget is spent.
	RestartOnGiveUp bool
}

// Store provides SQLite-backed persistence for the Teacher Console.
type Store struct {
	mu sync.Mutex
	db *sql.DB
}

// Open opens (or creates) the SQLite database at dbPath and initializes the schema.
func Open(dbPath string) (*Store, error) {
	if strings.TrimSpace(dbPath) == "" {
		dbPath = "nexlab-teacher.db"
	}
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=3000;`); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

func (s *Store) initSchema() error {
	const ddl = `
CREATE TABLE IF NOT EXISTS teacher_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	channel TEXT NOT NULL DEFAULT '',
	auth_username TEXT NOT NULL DEFAULT 'admin',
	auth_password_hash TEXT NOT NULL DEFAULT '',
	use_multicast INTEGER NOT NULL DEFAULT 1,
	fingerprint_enabled INTEGER NOT NULL DEFAULT 0,
	disable_update_check INTEGER NOT NULL DEFAULT 0,
	update_prefix TEXT NOT NULL DEFAULT '',
	update_proxy TEXT NOT NULL DEFAULT '',
	dark INTEGER NOT NULL DEFAULT 0,
	collect_save_dir TEXT NOT NULL DEFAULT '',
	monitor_fps REAL NOT NULL DEFAULT 15,
	monitor_qual REAL NOT NULL DEFAULT 75,
	speaker_volume REAL NOT NULL DEFAULT 75,
	mic_volume REAL NOT NULL DEFAULT 80,
	speaker_muted INTEGER NOT NULL DEFAULT 0,
	mic_muted INTEGER NOT NULL DEFAULT 0,
	policy_mode TEXT NOT NULL DEFAULT 'blacklist',
	blocked_apps TEXT NOT NULL DEFAULT '',
	allowed_apps TEXT NOT NULL DEFAULT '',
	blocked_sites TEXT NOT NULL DEFAULT '',
	roster TEXT NOT NULL DEFAULT '',
	classes TEXT NOT NULL DEFAULT '',
	bind_addr TEXT NOT NULL DEFAULT '',
	offline_timeout INTEGER NOT NULL DEFAULT 15,
	max_rate_kbps INTEGER NOT NULL DEFAULT 72000,
	mcast_chunk INTEGER NOT NULL DEFAULT 1200,
	broadcast_fps INTEGER NOT NULL DEFAULT 15,
	broadcast_qual INTEGER NOT NULL DEFAULT 85,
	lock_message TEXT NOT NULL DEFAULT '',
	lock_on_disconnect INTEGER NOT NULL DEFAULT 0,
	lock_on_disconnect_after INTEGER NOT NULL DEFAULT 10,
	verify_signatures INTEGER NOT NULL DEFAULT 0,
	restart_on_give_up INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS channel_history (
	channel TEXT PRIMARY KEY,
	last_used_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS groups (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	leader_id TEXT NOT NULL DEFAULT '',
	members_json TEXT NOT NULL DEFAULT '[]',
	sort_order INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS students (
	id TEXT PRIMARY KEY,
	class_name TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	student_no TEXT NOT NULL DEFAULT '',
	machine_name TEXT NOT NULL DEFAULT '',
	mac TEXT NOT NULL DEFAULT '',
	group_id TEXT NOT NULL DEFAULT '',
	seat_row INTEGER NOT NULL DEFAULT 0,
	seat_col INTEGER NOT NULL DEFAULT 0,
	checked_in INTEGER NOT NULL DEFAULT 0,
	last_seen INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS chat_messages (
	id TEXT PRIMARY KEY,
	sender_id TEXT NOT NULL DEFAULT '',
	sender TEXT NOT NULL DEFAULT '',
	text TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS exam_papers (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	duration_sec INTEGER NOT NULL DEFAULT 0,
	questions_json TEXT NOT NULL DEFAULT '[]',
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS exam_submissions (
	paper_id TEXT NOT NULL,
	student_id TEXT NOT NULL,
	answers_json TEXT NOT NULL DEFAULT '{}',
	score INTEGER NOT NULL DEFAULT 0,
	max_score INTEGER NOT NULL DEFAULT 0,
	submitted_at INTEGER NOT NULL,
	essay_scores_json TEXT NOT NULL DEFAULT '{}',
	PRIMARY KEY (paper_id, student_id)
);
CREATE TABLE IF NOT EXISTS exam_reopened (
	paper_id TEXT NOT NULL,
	student_id TEXT NOT NULL,
	PRIMARY KEY (paper_id, student_id)
);`
	if _, err := s.db.Exec(ddl); err != nil {
		return err
	}
	// Safe migrations for existing databases created prior to auth columns.
	_, _ = s.db.Exec(`ALTER TABLE teacher_settings ADD COLUMN auth_username TEXT NOT NULL DEFAULT 'admin'`)
	_, _ = s.db.Exec(`ALTER TABLE students ADD COLUMN class_name TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE students ADD COLUMN name TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE teacher_settings ADD COLUMN auth_password_hash TEXT NOT NULL DEFAULT ''`)
	for column, definition := range map[string]string{
		"fingerprint_enabled":      "INTEGER NOT NULL DEFAULT 0",
		"disable_update_check":     "INTEGER NOT NULL DEFAULT 0",
		"update_prefix":            "TEXT NOT NULL DEFAULT ''",
		"update_proxy":             "TEXT NOT NULL DEFAULT ''",
		"lock_on_disconnect":       "INTEGER NOT NULL DEFAULT 0",
		"lock_on_disconnect_after": "INTEGER NOT NULL DEFAULT 10",
		"verify_signatures":        "INTEGER NOT NULL DEFAULT 0",
		"restart_on_give_up":       "INTEGER NOT NULL DEFAULT 0",
		"roster":                   "TEXT NOT NULL DEFAULT ''",
		"classes":                  "TEXT NOT NULL DEFAULT ''",
		"bind_addr":                "TEXT NOT NULL DEFAULT ''",
		"offline_timeout":          "INTEGER NOT NULL DEFAULT 15",
		"max_rate_kbps":            "INTEGER NOT NULL DEFAULT 72000",
		"mcast_chunk":              "INTEGER NOT NULL DEFAULT 1200",
		"broadcast_fps":            "INTEGER NOT NULL DEFAULT 15",
		"broadcast_qual":           "INTEGER NOT NULL DEFAULT 85",
	} {
		var exists int
		if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('teacher_settings') WHERE name=?`, column).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			if _, err := s.db.Exec(`ALTER TABLE teacher_settings ADD COLUMN ` + column + ` ` + definition); err != nil {
				return err
			}
		}
	}
	// Manual (essay) grading results, persisted alongside the submission row.
	_, _ = s.db.Exec(`ALTER TABLE exam_submissions ADD COLUMN essay_scores_json TEXT NOT NULL DEFAULT '{}'`)
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) LoadSettings() (TeacherSettings, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out TeacherSettings
	var useMcast, dark, spkMuted, micMuted, lockOnDisconnect, verifySignatures, restartOnGiveUp int
	row := s.db.QueryRow(`SELECT channel, auth_username, auth_password_hash, use_multicast, dark, collect_save_dir, monitor_fps, monitor_qual,
		speaker_volume, mic_volume, speaker_muted, mic_muted, policy_mode, blocked_apps, allowed_apps, blocked_sites, roster, lock_message, fingerprint_enabled, disable_update_check, update_prefix, update_proxy,
		lock_on_disconnect, lock_on_disconnect_after, verify_signatures, restart_on_give_up, classes,
		bind_addr, offline_timeout, max_rate_kbps, mcast_chunk, broadcast_fps, broadcast_qual
		FROM teacher_settings WHERE id = 1`)
	err := row.Scan(
		&out.Channel, &out.AuthUsername, &out.AuthPasswordHash, &useMcast, &dark, &out.CollectSaveDir, &out.MonitorFPS, &out.MonitorQual,
		&out.SpeakerVolume, &out.MicVolume, &spkMuted, &micMuted,
		&out.PolicyMode, &out.BlockedApps, &out.AllowedApps, &out.BlockedSites, &out.Roster, &out.LockMessage, &out.FingerprintEnabled, &out.DisableUpdateCheck, &out.UpdatePrefix, &out.UpdateProxy,
		&lockOnDisconnect, &out.LockOnDisconnectAfter, &verifySignatures, &restartOnGiveUp, &out.Classes,
		&out.BindAddr, &out.OfflineTimeout, &out.MaxRateKBps, &out.McastChunk, &out.BroadcastFPS, &out.BroadcastQual,
	)
	if err == sql.ErrNoRows {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	out.UseMulticast = useMcast != 0
	out.Dark = dark != 0
	out.SpeakerMuted = spkMuted != 0
	out.MicMuted = micMuted != 0
	out.LockOnDisconnect = lockOnDisconnect != 0
	out.VerifySignatures = verifySignatures != 0
	out.RestartOnGiveUp = restartOnGiveUp != 0
	if out.LockOnDisconnectAfter <= 0 {
		out.LockOnDisconnectAfter = 10
	}
	if out.OfflineTimeout <= 0 {
		out.OfflineTimeout = 15
	}
	if out.MaxRateKBps <= 0 {
		out.MaxRateKBps = 72000
	}
	if out.McastChunk <= 0 {
		out.McastChunk = 1200
	}
	if out.BroadcastFPS <= 0 {
		out.BroadcastFPS = 15
	}
	if out.BroadcastQual <= 0 {
		out.BroadcastQual = 85
	}
	return out, true, nil
}

func (s *Store) SaveSettings(cfg TeacherSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(cfg.AuthUsername) == "" {
		cfg.AuthUsername = "admin"
	}
	_, err := s.db.Exec(`INSERT INTO teacher_settings (
		id, channel, auth_username, auth_password_hash, use_multicast, dark, collect_save_dir, monitor_fps, monitor_qual,
		speaker_volume, mic_volume, speaker_muted, mic_muted,
		policy_mode, blocked_apps, allowed_apps, blocked_sites, roster, lock_message, fingerprint_enabled, disable_update_check, update_prefix, update_proxy,
		lock_on_disconnect, lock_on_disconnect_after, verify_signatures, restart_on_give_up, classes,
		bind_addr, offline_timeout, max_rate_kbps, mcast_chunk, broadcast_fps, broadcast_qual, updated_at
	) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		channel=excluded.channel,
		auth_username=excluded.auth_username,
		auth_password_hash=excluded.auth_password_hash,
		use_multicast=excluded.use_multicast,
		fingerprint_enabled=excluded.fingerprint_enabled,
		disable_update_check=excluded.disable_update_check,
		update_prefix=excluded.update_prefix,
		update_proxy=excluded.update_proxy,
		dark=excluded.dark,
		collect_save_dir=excluded.collect_save_dir,
		monitor_fps=excluded.monitor_fps,
		monitor_qual=excluded.monitor_qual,
		speaker_volume=excluded.speaker_volume,
		mic_volume=excluded.mic_volume,
		speaker_muted=excluded.speaker_muted,
		mic_muted=excluded.mic_muted,
		policy_mode=excluded.policy_mode,
		blocked_apps=excluded.blocked_apps,
		allowed_apps=excluded.allowed_apps,
		blocked_sites=excluded.blocked_sites,
		roster=excluded.roster,
		lock_message=excluded.lock_message,
		lock_on_disconnect=excluded.lock_on_disconnect,
		lock_on_disconnect_after=excluded.lock_on_disconnect_after,
		verify_signatures=excluded.verify_signatures,
		restart_on_give_up=excluded.restart_on_give_up,
		classes=excluded.classes,
		bind_addr=excluded.bind_addr,
		offline_timeout=excluded.offline_timeout,
		max_rate_kbps=excluded.max_rate_kbps,
		mcast_chunk=excluded.mcast_chunk,
		broadcast_fps=excluded.broadcast_fps,
		broadcast_qual=excluded.broadcast_qual,
		updated_at=excluded.updated_at`,
		cfg.Channel, cfg.AuthUsername, cfg.AuthPasswordHash, boolToInt(cfg.UseMulticast), boolToInt(cfg.Dark), cfg.CollectSaveDir,
		cfg.MonitorFPS, cfg.MonitorQual, cfg.SpeakerVolume, cfg.MicVolume,
		boolToInt(cfg.SpeakerMuted), boolToInt(cfg.MicMuted),
		cfg.PolicyMode, cfg.BlockedApps, cfg.AllowedApps, cfg.BlockedSites, cfg.Roster, cfg.LockMessage, boolToInt(cfg.FingerprintEnabled),
		boolToInt(cfg.DisableUpdateCheck), cfg.UpdatePrefix, cfg.UpdateProxy,
		boolToInt(cfg.LockOnDisconnect), cfg.LockOnDisconnectAfter, boolToInt(cfg.VerifySignatures), boolToInt(cfg.RestartOnGiveUp), cfg.Classes,
		cfg.BindAddr, cfg.OfflineTimeout, cfg.MaxRateKBps, cfg.McastChunk, cfg.BroadcastFPS, cfg.BroadcastQual, time.Now().UnixMilli(),
	)
	return err
}

func (s *Store) TouchChannel(channel string) error {
	channel = strings.TrimSpace(channel)
	if channel == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO channel_history (channel, last_used_at) VALUES (?, ?)
		ON CONFLICT(channel) DO UPDATE SET last_used_at=excluded.last_used_at`,
		channel, time.Now().UnixMilli())
	return err
}

func (s *Store) ListRecentChannels(limit int) ([]string, error) {
	if limit <= 0 {
		limit = 8
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT channel FROM channel_history ORDER BY last_used_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ch string
		if err := rows.Scan(&ch); err == nil && ch != "" {
			out = append(out, ch)
		}
	}
	return out, rows.Err()
}

func (s *Store) SaveGroups(groups []core.GroupInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM groups`); err != nil {
		_ = tx.Rollback()
		return err
	}
	for i, g := range groups {
		membersJSON, _ := json.Marshal(g.Members)
		if _, err := tx.Exec(`INSERT INTO groups (id, name, leader_id, members_json, sort_order) VALUES (?, ?, ?, ?, ?)`,
			g.ID, g.Name, g.LeaderID, string(membersJSON), i); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) LoadGroups() ([]core.GroupInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, name, leader_id, members_json FROM groups ORDER BY sort_order ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.GroupInfo
	for rows.Next() {
		var g core.GroupInfo
		var membersJSON string
		if err := rows.Scan(&g.ID, &g.Name, &g.LeaderID, &membersJSON); err != nil {
			continue
		}
		_ = json.Unmarshal([]byte(membersJSON), &g.Members)
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) UpsertStudent(st core.StudentInfo) error {
	if st.ID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO students (id, class_name, name, student_no, machine_name, mac, group_id, seat_row, seat_col, checked_in, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			class_name=excluded.class_name,
			name=excluded.name,
			student_no=excluded.student_no,
			machine_name=excluded.machine_name,
			mac=excluded.mac,
			group_id=excluded.group_id,
			seat_row=excluded.seat_row,
			seat_col=excluded.seat_col,
			checked_in=excluded.checked_in,
			last_seen=excluded.last_seen`,
		st.ID, st.ClassName, st.Name, st.StudentNo, st.MachineName, st.MAC, st.GroupID, st.Seat.Row, st.Seat.Col,
		boolToInt(st.CheckedIn), st.LastSeen.UnixMilli(),
	)
	return err
}

func (s *Store) LoadStudents() ([]core.StudentInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, class_name, name, student_no, machine_name, mac, group_id, seat_row, seat_col, checked_in, last_seen FROM students`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.StudentInfo
	for rows.Next() {
		var st core.StudentInfo
		var checkedIn int
		var lastSeenMs int64
		if err := rows.Scan(&st.ID, &st.ClassName, &st.Name, &st.StudentNo, &st.MachineName, &st.MAC, &st.GroupID, &st.Seat.Row, &st.Seat.Col, &checkedIn, &lastSeenMs); err != nil {
			continue
		}
		st.CheckedIn = checkedIn != 0
		st.Status = core.StatusOffline
		if lastSeenMs > 0 {
			st.LastSeen = time.UnixMilli(lastSeenMs)
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) DeleteStudents(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM students WHERE id = ?`, id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SaveChat(msg core.ChatMessage) error {
	if msg.ID == "" {
		msg.ID = time.Now().Format("20060102150405.000000000")
	}
	createdAt := msg.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT OR IGNORE INTO chat_messages (id, sender_id, sender, text, created_at) VALUES (?, ?, ?, ?, ?)`,
		msg.ID, msg.SenderID, msg.Sender, msg.Text, createdAt.UnixMilli())
	return err
}

func (s *Store) LoadChats(limit int) ([]core.ChatMessage, error) {
	if limit <= 0 {
		limit = 200
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Select the newest `limit` messages, then return them in chronological order.
	rows, err := s.db.Query(`SELECT id, sender_id, sender, text, created_at FROM (
		SELECT id, sender_id, sender, text, created_at, rowid AS rid FROM chat_messages ORDER BY created_at DESC, rid DESC LIMIT ?
	) ORDER BY created_at ASC, rid ASC`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.ChatMessage
	for rows.Next() {
		var m core.ChatMessage
		var ts int64
		if err := rows.Scan(&m.ID, &m.SenderID, &m.Sender, &m.Text, &ts); err != nil {
			continue
		}
		m.CreatedAt = time.UnixMilli(ts)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SaveExamPaper(p core.ExamPaper) error {
	qJSON, _ := json.Marshal(p.Questions)
	published := p.PublishedAt
	if published.IsZero() {
		published = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO exam_papers (id, title, duration_sec, questions_json, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title=excluded.title,
			duration_sec=excluded.duration_sec,
			questions_json=excluded.questions_json,
			created_at=excluded.created_at`,
		p.ID, p.Title, p.DurationSec, string(qJSON), published.UnixMilli())
	return err
}

func (s *Store) LoadLatestExamPaper() (*core.ExamPaper, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p core.ExamPaper
	var qJSON string
	var created int64
	err := s.db.QueryRow(`SELECT id, title, duration_sec, questions_json, created_at FROM exam_papers ORDER BY created_at DESC LIMIT 1`).
		Scan(&p.ID, &p.Title, &p.DurationSec, &qJSON, &created)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(qJSON), &p.Questions)
	if created > 0 {
		p.PublishedAt = time.UnixMilli(created)
	}
	return &p, nil
}

// SaveExamSubmission upserts a submission row. When sub.EssayScores is non-nil
// the persisted manual (essay) scores are replaced as well; a nil map leaves
// previously stored essay scores untouched.
func (s *Store) SaveExamSubmission(sub core.ExamSubmission) error {
	aJSON, _ := json.Marshal(sub.Answers)
	ts := sub.Submitted
	if ts.IsZero() {
		ts = time.Now()
	}
	essayJSON := "{}"
	keepEssay := 1
	if sub.EssayScores != nil {
		b, err := json.Marshal(sub.EssayScores)
		if err != nil {
			return err
		}
		essayJSON = string(b)
		keepEssay = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO exam_submissions (paper_id, student_id, answers_json, score, max_score, submitted_at, essay_scores_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(paper_id, student_id) DO UPDATE SET
			answers_json=excluded.answers_json,
			score=excluded.score,
			max_score=excluded.max_score,
			submitted_at=excluded.submitted_at,
			essay_scores_json=CASE WHEN ? = 1 THEN exam_submissions.essay_scores_json ELSE excluded.essay_scores_json END`,
		sub.PaperID, sub.StudentID, string(aJSON), sub.Score, sub.MaxScore, ts.UnixMilli(), essayJSON, keepEssay)
	return err
}

// SaveExamEssayScores updates only the manual grading results (and the
// recomputed score) of an existing submission row.
func (s *Store) SaveExamEssayScores(paperID, studentID string, essayScores map[string]int, score, maxScore int) error {
	if essayScores == nil {
		essayScores = map[string]int{}
	}
	b, err := json.Marshal(essayScores)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE exam_submissions SET essay_scores_json = ?, score = ?, max_score = ? WHERE paper_id = ? AND student_id = ?`,
		string(b), score, maxScore, paperID, studentID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteExamSubmission removes one student's submission after a teacher
// reopens the paper, so a restart does not resurrect the old locked row.
func (s *Store) DeleteExamSubmission(paperID, studentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM exam_submissions WHERE paper_id = ? AND student_id = ?`, paperID, studentID)
	return err
}

// SaveExamReopened remembers that a teacher unlocked one student's paper, so a
// teacher restart does not silently re-lock a student who is still answering.
func (s *Store) SaveExamReopened(paperID, studentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT OR IGNORE INTO exam_reopened (paper_id, student_id) VALUES (?, ?)`, paperID, studentID)
	return err
}

// DeleteExamReopened clears the unlock once the student submitted again.
func (s *Store) DeleteExamReopened(paperID, studentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM exam_reopened WHERE paper_id = ? AND student_id = ?`, paperID, studentID)
	return err
}

func (s *Store) LoadExamReopened(paperID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT student_id FROM exam_reopened WHERE paper_id = ?`, paperID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			continue
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) LoadExamSubmissions(paperID string) ([]core.ExamSubmission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT paper_id, student_id, answers_json, score, max_score, submitted_at, essay_scores_json FROM exam_submissions WHERE paper_id = ?`, paperID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.ExamSubmission
	for rows.Next() {
		var sub core.ExamSubmission
		var aJSON, essayJSON string
		var ts int64
		if err := rows.Scan(&sub.PaperID, &sub.StudentID, &aJSON, &sub.Score, &sub.MaxScore, &ts, &essayJSON); err != nil {
			continue
		}
		_ = json.Unmarshal([]byte(aJSON), &sub.Answers)
		var essay map[string]int
		if err := json.Unmarshal([]byte(essayJSON), &essay); err == nil && len(essay) > 0 {
			sub.EssayScores = essay
		}
		sub.Submitted = time.UnixMilli(ts)
		out = append(out, sub)
	}
	return out, rows.Err()
}
