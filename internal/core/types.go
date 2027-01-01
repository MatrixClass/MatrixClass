package core

import (
	"time"
)

type Role string

const (
	RoleTeacher Role = "teacher"
	RoleStudent Role = "student"
)

type StudentStatus string

const (
	StatusOffline    StudentStatus = "offline"
	StatusOnline     StudentStatus = "online"
	StatusBroadcast  StudentStatus = "broadcasting"
	StatusLocked     StudentStatus = "locked"
	StatusControlled StudentStatus = "controlled"
	StatusExamining  StudentStatus = "examining"
	StatusHandRaised StudentStatus = "hand_raised"
)

type SeatPos struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

type StudentInfo struct {
	ID          string        `json:"id"`
	ClassName   string        `json:"class_name"`
	Name        string        `json:"name"`
	StudentNo   string        `json:"student_no"`
	MachineName string        `json:"machine_name"`
	IP          string        `json:"ip"`
	MAC         string        `json:"mac"`
	Channel     string        `json:"channel"`
	GroupID     string        `json:"group_id"`
	Seat        SeatPos       `json:"seat"`
	Status      StudentStatus `json:"status"`
	HandRaised  bool          `json:"hand_raised"`
	CheckedIn   bool          `json:"checked_in"`
	LastSeen    time.Time     `json:"last_seen"`
	RTTMs       int           `json:"rtt_ms"`
	LossRate    float64       `json:"loss_rate"`
	// LinkSpeedMbps is the negotiated speed of the student's classroom NIC.
	LinkSpeedMbps int `json:"link_speed_mbps,omitempty"`
}

type GroupInfo struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	LeaderID string   `json:"leader_id"`
	Members  []string `json:"members"`
}

type ChatMessage struct {
	ID        string    `json:"id"`
	SenderID  string    `json:"sender_id"`
	Sender    string    `json:"sender"`
	TargetID  string    `json:"target_id"`
	GroupID   string    `json:"group_id,omitempty"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
}

type BroadcastMode string

const (
	BroadcastFullScreen BroadcastMode = "fullscreen"
	BroadcastWindowed   BroadcastMode = "windowed"
)

type VideoCodec string

const (
	CodecH264MFT   VideoCodec = "h264_mft"
	CodecFrameZstd VideoCodec = "frame_zstd"
)

type VideoFrame struct {
	Seq       uint64     `json:"seq"`
	Codec     VideoCodec `json:"codec"`
	Width     int        `json:"width"`
	Height    int        `json:"height"`
	KeyFrame  bool       `json:"key_frame"`
	Timestamp int64      `json:"ts"`
	Data      []byte     `json:"data"`
	NV12Y     []byte     `json:"-"`
	NV12UV    []byte     `json:"-"`
	StrideY   int        `json:"-"`
	StrideUV  int        `json:"-"`
	// ScreenIndex is the source display of a multi-screen broadcast frame.
	// Zero is the primary/only display.
	ScreenIndex int `json:"-"`
}

type AudioFrame struct {
	Seq        uint64 `json:"seq"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
	Timestamp  int64  `json:"ts"`
	Data       []byte `json:"data"`
}

type BroadcastConfig struct {
	Mode         BroadcastMode `json:"mode"`
	WithAudio    bool          `json:"with_audio"`
	FPS          int           `json:"fps"`
	Quality      int           `json:"quality"`
	UseMulticast bool          `json:"use_multicast"`
	SourceID     string        `json:"source_id"`
	// Screens lists the teacher displays to broadcast, in the order reported by
	// ScreenInfo.Index. Empty means "only the primary display", which keeps the
	// single-screen wire format (no frame header) for old student builds.
	Screens []int `json:"screens,omitempty"`
	// ForceFullscreen makes the student viewer full screen, above other windows
	// and not closable, so the broadcast can't be shrunk to a window and ignored.
	ForceFullscreen bool `json:"force_fullscreen,omitempty"`
}

// ScreenInfo describes one display of the teacher machine.
type ScreenInfo struct {
	Index   int    `json:"index"`
	Name    string `json:"name,omitempty"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Primary bool   `json:"primary,omitempty"`
}

// BroadcastHealth is the teacher-side health of the screen broadcast. It is
// reported to students so a failed capture/encode/send is visible instead of
// silently showing a test pattern or a frozen last frame.
type BroadcastHealth struct {
	Active              bool   `json:"active"`
	Healthy             bool   `json:"healthy"`
	Message             string `json:"message,omitempty"`
	ConsecutiveFailures int    `json:"consecutive_failures,omitempty"`
	UpdatedAt           int64  `json:"updated_at,omitempty"`
}

type MonitorConfig struct {
	TargetIDs []string `json:"target_ids"`
	Width     int      `json:"width"`
	Height    int      `json:"height"`
	FPS       int      `json:"fps"`
	Quality   int      `json:"quality"`
	Reset     bool     `json:"reset,omitempty"`
}

type TheatreState struct {
	Playing       bool    `json:"playing"`
	Stopped       bool    `json:"stopped,omitempty"`
	Media         string  `json:"media"`
	StreamURL     string  `json:"stream_url,omitempty"`
	SessionStream bool    `json:"session_stream,omitempty"`
	Position      float64 `json:"position"`
	Duration      float64 `json:"duration"`
	Volume        float32 `json:"volume"`
}

type InputEventKind string

const (
	InputMouseMove  InputEventKind = "mouse_move"
	InputMouseDown  InputEventKind = "mouse_down"
	InputMouseUp    InputEventKind = "mouse_up"
	InputMouseWheel InputEventKind = "mouse_wheel"
	InputKeyDown    InputEventKind = "key_down"
	InputKeyUp      InputEventKind = "key_up"
)

type RemoteInputEvent struct {
	Kind   InputEventKind `json:"kind"`
	X      float64        `json:"x"`
	Y      float64        `json:"y"`
	Button int            `json:"button"`
	Delta  int            `json:"delta"`
	VKCode uint16         `json:"vk_code"`
}

const ClassroomProxyAddr = "127.0.0.1:39104"

type PolicyResult struct {
	Status string `json:"status"`
}

type PolicyRule struct {
	Mode           string   `json:"mode"`
	BlockedApps    []string `json:"blocked_apps"`
	AllowedApps    []string `json:"allowed_apps"`
	BlockedDomains []string `json:"blocked_domains"`
	AllowedDomains []string `json:"allowed_domains"`
	LockScreen     bool     `json:"lock_screen"`
	LockMessage    string   `json:"lock_message"`
	// LockOnDisconnect is optional (default off): when true and the student
	// has not heard from the teacher for LockOnDisconnectAfter seconds
	// (network cable pulled, teacher unreachable), the student screen locks
	// until the teacher connection comes back.
	LockOnDisconnect      bool `json:"lock_on_disconnect,omitempty"`
	LockOnDisconnectAfter int  `json:"lock_on_disconnect_after,omitempty"`
	// VerifySignatures requires whitelisted applications to carry a valid
	// Authenticode signature (Windows). Older students ignore the field, so
	// the rule still works for them as a plain path/name whitelist.
	VerifySignatures bool `json:"verify_signatures,omitempty"`
	// RestartOnGiveUp is optional (default off): tells the student watchdog
	// (matrixclass-student -watchdog / -service run) to keep retrying slowly after the restart budget is
	// exhausted instead of exiting. Older students ignore the field.
	RestartOnGiveUp bool `json:"restart_on_give_up,omitempty"`
	// BlockInternet is optional (default off): per-student "禁止上网" set from
	// the teacher's student context menu. The student starts its local domain
	// filter proxy in block-all mode and (Windows) points the system WinINET
	// proxy at it, so browsers and other system-proxy clients lose internet
	// access. Older students ignore the field.
	BlockInternet bool `json:"block_internet,omitempty"`
}

type PowerAction string

const (
	PowerShutdown PowerAction = "shutdown"
	PowerReboot   PowerAction = "reboot"
	PowerLogoff   PowerAction = "logoff"
	PowerWake     PowerAction = "wake"
)

// PowerCommand is one remote power request. Message and Seconds are the
// "shut down in N seconds" notice shown on the student machine; Force skips
// the notice and kills apps without asking.
type PowerCommand struct {
	Action  PowerAction `json:"action"`
	MAC     string      `json:"mac,omitempty"`
	Message string      `json:"message,omitempty"`
	Seconds uint32      `json:"seconds,omitempty"`
	Force   bool        `json:"force,omitempty"`
}

// CloseProgramsRequest asks a student machine to close programs: Only names
// the ones to close (empty = every program), Keep lists exceptions. Both use
// the policy's name/path pattern syntax; system processes and the student
// itself are never closed whatever the lists say.
type CloseProgramsRequest struct {
	Only []string `json:"only,omitempty"`
	Keep []string `json:"keep,omitempty"`
}

// ProgramInfo is one running program a student reports: it owns a visible
// window, so it is something the teacher can close.
type ProgramInfo struct {
	Name string `json:"name"`
	Path string `json:"path,omitempty"`
}

// CloseProgramsResult is what a student reports back: the programs it closed
// and the ones another account owns, which it cannot end.
type CloseProgramsResult struct {
	Closed []string `json:"closed,omitempty"`
	Failed []string `json:"failed,omitempty"`
}

type TransferDirection string

const (
	TransferSend    TransferDirection = "send"
	TransferCollect TransferDirection = "collect"
	TransferSubmit  TransferDirection = "submit"
)

type TransferTask struct {
	ID         string            `json:"id"`
	Direction  TransferDirection `json:"direction"`
	FileName   string            `json:"file_name"`
	LocalPath  string            `json:"local_path"`
	RemotePath string            `json:"remote_path"`
	TotalBytes int64             `json:"total_bytes"`
	DoneBytes  int64             `json:"done_bytes"`
	SHA256     string            `json:"sha256"`
	AutoOpen   bool              `json:"auto_open"`
	StudentID  string            `json:"student_id"`
	Status     string            `json:"status"`
	Error      string            `json:"error,omitempty"`
}

type QuestionKind string

const (
	QuestionSingle QuestionKind = "single"
	QuestionMulti  QuestionKind = "multi"
	QuestionBool   QuestionKind = "bool"
	QuestionEssay  QuestionKind = "essay"
)

type ExamQuestion struct {
	ID      string       `json:"id"`
	Kind    QuestionKind `json:"kind"`
	Prompt  string       `json:"prompt"`
	Options []string     `json:"options,omitempty"`
	Answer  []string     `json:"answer,omitempty"`
	Points  int          `json:"points"`
}

type ExamPaper struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	DurationSec int            `json:"duration_sec"`
	PublishedAt time.Time      `json:"published_at,omitempty"`
	Questions   []ExamQuestion `json:"questions"`
}

type ExamSubmission struct {
	PaperID   string              `json:"paper_id"`
	StudentID string              `json:"student_id"`
	Answers   map[string][]string `json:"answers"`
	Score     int                 `json:"score"`
	MaxScore  int                 `json:"max_score"`
	Submitted time.Time           `json:"submitted"`
	// EssayScores holds teacher-assigned points per essay question ID. It is
	// authoritative only on the teacher side; values received from students
	// are ignored by exam.Service.SubmitAnswer.
	EssayScores map[string]int `json:"essay_scores,omitempty"`
}

// ExamRejection is the teacher's refusal of a student submission. Code is
// "closed" (deadline passed), "locked" (a submission already exists) or
// "rejected" (anything else); the student client rolls back its local
// "submitted" state on anything but "locked".
type ExamRejection struct {
	PaperID string `json:"paper_id"`
	Code    string `json:"code"`
}

type ExamStats struct {
	PaperID        string             `json:"paper_id"`
	TotalSubmitted int                `json:"total_submitted"`
	AverageScore   float64            `json:"average_score"`
	QuestionRates  map[string]float64 `json:"question_rates"`
}

type TransportStats struct {
	ActiveSessions int     `json:"active_sessions"`
	TxBytesPerSec  uint64  `json:"tx_bytes_per_sec"`
	RxBytesPerSec  uint64  `json:"rx_bytes_per_sec"`
	PacketLossRate float64 `json:"packet_loss_rate"`
}
