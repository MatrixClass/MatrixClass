package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"time"

	"nexlab/internal/core"
	"nexlab/internal/exam"
	"nexlab/internal/filetransfer"
	"nexlab/internal/protocol"
	"nexlab/internal/transport"
)

func (rt *Runtime) wireHandlers() {
	rt.Classroom.OnChange(func() {
		rt.App.Invalidate()
	})
	rt.Exam.OnChange(func() {
		rt.App.Invalidate()
	})
	rt.Transport.OnSession(func(sess core.Session) {
		rt.Files.RegisterSession(sess.ID(), sess)
		rt.goLifecycle(func(ctx context.Context) { rt.acceptFileStreams(ctx, sess) })
	})
	rt.Transport.OnEnvelope(func(sess core.Session, env protocol.Envelope) {
		senderID := env.SenderID
		if senderID == "" {
			senderID = sess.ID()
		}
		// Once a session has registered, its identity is fixed: ignore a
		// different SenderID claimed in later envelopes.
		bound, registered := rt.studentForSession(sess.ID())
		if registered {
			senderID = bound
		}
		if !registered && requiresRegisteredStudent(env.Type) {
			return
		}
		switch env.Type {
		case protocol.MsgBroadcastRefresh:
			if registered && rt.App.BroadcastingTo(senderID) {
				now := time.Now().UnixMilli()
				last := rt.lastRefresh.Load()
				if now-last >= 1000 && rt.lastRefresh.CompareAndSwap(last, now) {
					rt.forceKeyFrame.Store(true)
				}
			}
		case protocol.MsgPong:
			var sentTs int64
			if err := json.Unmarshal(env.Payload, &sentTs); err == nil && sentTs > 0 {
				rtt := int(time.Now().UnixMilli() - sentTs)
				if rtt < 0 {
					rtt = 0
				}
				_ = rt.Classroom.UpdateTelemetry(senderID, rtt, rt.Transport.Stats().PacketLossRate)
			}
		case protocol.MsgLinkSpeed:
			var req struct {
				Mbps int `json:"mbps"`
			}
			if err := json.Unmarshal(env.Payload, &req); err == nil {
				_ = rt.Classroom.UpdateLinkSpeed(senderID, req.Mbps)
			}
		case protocol.MsgStudentRegister:
			var st core.StudentInfo
			if err := json.Unmarshal(env.Payload, &st); err == nil {
				if st.ID == "" {
					st.ID = sess.ID()
				}
				if !rt.bindSessionStudent(sess, st.ID) {
					log.Printf("reject register: student %s already bound to another live session (from %s)", st.ID, sess.RemoteAddr())
					return
				}
				rt.Files.RegisterSession(st.ID, sess)
				rt.Files.RegisterStudentMeta(filetransfer.StudentMeta{
					ID:        st.ID,
					StudentNo: st.StudentNo,
				})
				if existing, ok := rt.Classroom.GetStudent(st.ID); ok {
					st.Seat = existing.Seat
					st.GroupID = existing.GroupID
					st.CheckedIn = existing.CheckedIn
					// Registration only carries the machine; keep the identity
					// the student checked in with.
					if st.Name == "" {
						st.Name = existing.Name
					}
					if st.StudentNo == "" {
						st.StudentNo = existing.StudentNo
					}
					if st.ClassName == "" {
						st.ClassName = existing.ClassName
					}
				} else if st.Seat.Row == 0 && st.Seat.Col == 0 {
					st.Seat = rt.nextFreeSeat()
				}
				st.IP = sess.RemoteAddr()
				st.Status = core.StatusOnline
				st.LastSeen = time.Now()
				rt.Classroom.UpsertStudent(st)
				log.Printf("classroom: registered channel=%s peer=%s", rt.channel, sess.RemoteAddr())
				if rt.Store != nil {
					_ = rt.Store.UpsertStudent(st)
				}
				rt.resyncCheckInState(sess, st)
				if request, rule := rt.App.PolicyForRegistration(st.ID); request != "" {
					if syncEnv, err := protocol.NewEnvelope(protocol.MsgPolicySync, rt.teacherID, rule); err == nil {
						syncEnv.RequestID, syncEnv.Channel, syncEnv.Timestamp = request, rt.channel, time.Now().UnixMilli()
						_ = sess.SendEnvelope(syncEnv)
					}
				}
				if rt.App.BroadcastingTo(st.ID) {
					rt.forceKeyFrame.Store(true)
					if bEnv, err := protocol.NewEnvelope(protocol.MsgBroadcastStart, rt.teacherID, rt.App.CurrentBroadcastConfig()); err == nil {
						bEnv.Channel = rt.channel
						bEnv.Timestamp = time.Now().UnixMilli()
						_ = sess.SendEnvelope(bEnv)
					}
				}
				if h := rt.App.BroadcastHealth(); h.Active {
					if hEnv, err := protocol.NewEnvelope(protocol.MsgBroadcastStatus, rt.teacherID, h); err == nil {
						hEnv.Channel = rt.channel
						hEnv.Timestamp = time.Now().UnixMilli()
						_ = sess.SendEnvelope(hEnv)
					}
				}
				if state, ok := rt.App.CurrentTheatrePlayback(); ok {
					if env, err := protocol.NewEnvelope(protocol.MsgTheatreControl, rt.teacherID, state); err == nil {
						env.Channel = rt.channel
						_ = sess.SendEnvelope(env)
					}
				}
				if locked, lockMsg := rt.App.ScreenLockedFor(st.ID); locked {
					if lEnv, err := protocol.NewEnvelope(protocol.MsgScreenLock, rt.teacherID, map[string]any{
						"locked":  true,
						"message": lockMsg,
					}); err == nil {
						lEnv.Channel = rt.channel
						lEnv.Timestamp = time.Now().UnixMilli()
						_ = sess.SendEnvelope(lEnv)
					}
				}
				if rt.App.MonitoringStudent(st.ID) {
					rt.resetStudentDecoder(st.ID + ":monitor")
					if mEnv, err := protocol.NewEnvelope(protocol.MsgMonitorControl, rt.teacherID, struct {
						Active bool `json:"active"`
						core.MonitorConfig
					}{
						Active: true,
						MonitorConfig: core.MonitorConfig{
							Width:   320,
							Height:  180,
							FPS:     int(rt.App.MonitorFPS()),
							Quality: int(rt.App.MonitorQual()),
							Reset:   true,
						},
					}); err == nil {
						mEnv.Channel = rt.channel
						mEnv.Timestamp = time.Now().UnixMilli()
						_ = sess.SendEnvelope(mEnv)
					}
				} else {
					rt.resetStudentDecoder(st.ID + ":monitor")
				}
			}
		case protocol.MsgPolicyResult:
			var result core.PolicyResult
			if json.Unmarshal(env.Payload, &result) == nil {
				rt.App.RecordPolicyResult(senderID, env.RequestID, result)
			}
		case protocol.MsgCloseProgramsOK:
			var result core.CloseProgramsResult
			if json.Unmarshal(env.Payload, &result) == nil {
				rt.App.RecordCloseProgramsResult(result)
			}
		case protocol.MsgCheckInSubmit:
			var req struct {
				StudentID string `json:"student_id"`
				ClassName string `json:"class_name"`
				Name      string `json:"name"`
				StudentNo string `json:"student_no"`
			}
			if err := json.Unmarshal(env.Payload, &req); err == nil {
				req.StudentID = senderID
				rt.Classroom.SubmitCheckIn(req.StudentID, req.Name, req.StudentNo)
				if st, ok := rt.Classroom.GetStudent(req.StudentID); ok {
					st.ClassName = req.ClassName
					rt.Classroom.UpsertStudent(st)
					if rt.Store != nil {
						_ = rt.Store.UpsertStudent(st)
					}
				}
			}
		case protocol.MsgHandRaise:
			var req struct {
				StudentID string `json:"student_id"`
				Raised    bool   `json:"raised"`
			}
			if err := json.Unmarshal(env.Payload, &req); err == nil {
				rt.Classroom.RaiseHand(senderID, req.Raised)
			}
		case protocol.MsgChat:
			var msg core.ChatMessage
			if err := json.Unmarshal(env.Payload, &msg); err == nil {
				msg.SenderID = senderID
				if msg.CreatedAt.IsZero() {
					msg.CreatedAt = time.Now()
				}
				rt.Classroom.AddChat(msg)
				if rt.Store != nil {
					_ = rt.Store.SaveChat(msg)
				}
			}
		case protocol.MsgExamAnswer:
			var sub core.ExamSubmission
			if err := json.Unmarshal(env.Payload, &sub); err == nil {
				studentID, ok := rt.studentForSession(sess.ID())
				if !ok {
					log.Printf("drop exam answer from unregistered session %s", sess.ID())
					break
				}
				sub.StudentID = studentID
				// Persist the server-graded result, not the student's
				// self-reported score. Submissions are single-shot unless the
				// teacher reopened the student, and late answers are rejected.
				graded, err := rt.Exam.SubmitAnswerChecked(sub, time.Now())
				if err != nil {
					log.Printf("reject exam answer from %s: %v", studentID, err)
					// Tell the student, so the client does not keep showing a
					// submission the teacher never recorded.
					rejection := core.ExamRejection{PaperID: sub.PaperID, Code: "rejected"}
					switch {
					case errors.Is(err, exam.ErrSubmissionLocked):
						rejection.Code = "locked"
					case errors.Is(err, exam.ErrExamClosed):
						rejection.Code = "closed"
					}
					if rej, rerr := protocol.NewEnvelope(protocol.MsgExamRejected, rt.teacherID, rejection); rerr == nil {
						rej.Channel = rt.channel
						rej.Timestamp = time.Now().UnixMilli()
						_ = sess.SendEnvelope(rej)
					}
					break
				}
				if rt.Store != nil {
					_ = rt.Store.SaveExamSubmission(graded)
					_ = rt.Store.DeleteExamReopened(graded.PaperID, graded.StudentID)
				}
			}
		case protocol.MsgFileRetryReq:
			var req struct {
				StudentID  string `json:"student_id"`
				FileName   string `json:"file_name"`
				RemotePath string `json:"remote_path"`
				SHA256     string `json:"sha256"`
				AutoOpen   bool   `json:"auto_open"`
			}
			if err := json.Unmarshal(env.Payload, &req); err == nil {
				// Only the requesting student may receive the retry; the
				// payload's student_id is not trusted.
				targetID, ok := rt.studentForSession(sess.ID())
				if !ok {
					targetID = senderID
				}
				if targetID != "" && rt.Files != nil {
					rt.goLifecycle(func(ctx context.Context) {
						_, _ = rt.Files.RetryDistribute(ctx, targetID, req.FileName, req.RemotePath, req.SHA256, req.AutoOpen)
					})
				}
			}
		case protocol.MsgRemoteAppListResp, protocol.MsgRemoteAppResult, protocol.MsgRemoteCommandOutput, protocol.MsgRemoteCommandResult, protocol.MsgProgramListResp:
			rt.App.HandleRemoteEnvelope(env)
		case protocol.MsgVideoFrame:
			var pkt videoStreamPacket
			if err := json.Unmarshal(env.Payload, &pkt); err == nil && len(pkt.Data) > 0 {
				rt.Classroom.TouchStudent(senderID)
				kind := pkt.Kind
				if kind != "demo" && kind != "remote" {
					if !rt.App.MonitoringStudent(senderID) {
						return
					}
					kind = "monitor"
				}
				decKey := senderID + ":" + kind
				frame, err := rt.decodeStudentFrame(decKey, pkt.Data)
				if err != nil {
					rt.resetStudentDecoder(decKey)
					if kind == "monitor" && rt.App.MonitoringStudent(senderID) && sess != nil {
						if mEnv, mErr := protocol.NewEnvelope(protocol.MsgMonitorControl, rt.teacherID, struct {
							Active bool `json:"active"`
							core.MonitorConfig
						}{
							Active: true,
							MonitorConfig: core.MonitorConfig{
								Width:   320,
								Height:  180,
								FPS:     int(rt.App.MonitorFPS()),
								Quality: int(rt.App.MonitorQual()),
								Reset:   true,
							},
						}); mErr == nil {
							mEnv.Channel = rt.channel
							mEnv.Timestamp = time.Now().UnixMilli()
							_ = sess.SendEnvelope(mEnv)
						}
					}
				}
				if err == nil && frame != nil {
					switch kind {
					case "remote":
						rt.App.UpdateRemoteFrame(senderID, frame)
					case "demo":
						rt.App.UpdateDemoFrame(senderID, frame)
						if rt.App.StudentDemoID() == senderID {
							_ = rt.Transport.BroadcastMulticast(pkt.Data)
						}
					default:
						rt.App.UpdateMonitorFrame(senderID, frame)
					}
				}
			}
		}
		rt.App.Invalidate()
	})
}

func requiresRegisteredStudent(msgType protocol.MsgType) bool {
	switch msgType {
	case protocol.MsgPolicyResult, protocol.MsgCheckInSubmit, protocol.MsgHandRaise, protocol.MsgChat,
		protocol.MsgExamAnswer, protocol.MsgFileRetryReq, protocol.MsgVideoFrame,
		protocol.MsgCloseProgramsOK, protocol.MsgProgramListResp,
		protocol.MsgRemoteAppListResp, protocol.MsgRemoteAppResult,
		protocol.MsgRemoteCommandOutput, protocol.MsgRemoteCommandResult:
		return true
	}
	return false
}

func (rt *Runtime) nextFreeSeat() core.SeatPos {
	used := make(map[core.SeatPos]bool)
	for _, st := range rt.Classroom.ListStudents() {
		used[st.Seat] = true
	}
	for idx := 0; idx < 256; idx++ {
		pos := core.SeatPos{Row: idx / 4, Col: idx % 4}
		if !used[pos] {
			return pos
		}
	}
	return core.SeatPos{}
}

func (rt *Runtime) acceptFileStreams(ctx context.Context, sess core.Session) {
	type streamAccepter interface {
		AcceptStream() (protocol.StreamKind, io.ReadWriteCloser, error)
	}
	ac, ok := sess.(streamAccepter)
	if !ok {
		return
	}
	for {
		kind, stream, err := ac.AcceptStream()
		if err != nil {
			return
		}
		select {
		case <-ctx.Done():
			_ = stream.Close()
			return
		default:
		}
		if kind == protocol.StreamMedia {
			if _, registered := rt.studentForSession(sess.ID()); !registered || !rt.goLifecycle(func(context.Context) {
				transport.ServeTheatreStream(stream, rt.serveTheatreStream)
			}) {
				_ = stream.Close()
			}
		} else if kind == protocol.StreamFile {
			rt.goLifecycle(func(taskCtx context.Context) {
				_ = rt.Files.HandleStreamFrom(taskCtx, sess.ID(), stream)
				rt.App.Invalidate()
			})
		} else {
			_ = stream.Close()
		}
	}
}

// bindSessionStudent records that sess registered as studentID. It refuses
// when studentID is already bound to a different session that is still live
// and comes from another host (an impersonation attempt); a reconnect from
// the same host replaces the stale binding.
func (rt *Runtime) bindSessionStudent(sess core.Session, studentID string) bool {
	rt.sessMu.Lock()
	defer rt.sessMu.Unlock()
	if rt.sessionStudents == nil {
		rt.sessionStudents = make(map[string]string)
	}
	for otherSess, otherStudent := range rt.sessionStudents {
		if otherSess == sess.ID() {
			continue
		}
		other := rt.liveSession(otherSess)
		if other == nil {
			// Prune bindings of sessions that have gone away.
			delete(rt.sessionStudents, otherSess)
			continue
		}
		if otherStudent != studentID {
			continue
		}
		if hostOf(other.RemoteAddr()) != hostOf(sess.RemoteAddr()) {
			return false
		}
		delete(rt.sessionStudents, otherSess)
	}
	rt.sessionStudents[sess.ID()] = studentID
	return true
}

func (rt *Runtime) studentForSession(sessID string) (string, bool) {
	rt.sessMu.RLock()
	defer rt.sessMu.RUnlock()
	id, ok := rt.sessionStudents[sessID]
	return id, ok
}

func (rt *Runtime) liveSession(sessID string) core.Session {
	if rt.Transport == nil {
		return nil
	}
	for _, s := range rt.Transport.Sessions() {
		if s.ID() == sessID {
			return s
		}
	}
	return nil
}

func hostOf(addr string) string {
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

func (rt *Runtime) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			env, err := protocol.NewEnvelope(protocol.MsgPing, rt.teacherID, time.Now().UnixMilli())
			if err == nil {
				env.Channel = rt.channel
				env.Timestamp = time.Now().UnixMilli()
				_ = rt.Transport.BroadcastControl(env, nil)
			}
			rt.markOfflineStudents(rt.Classroom.MarkOfflineStale(rt.App.OfflineTimeout()))
		}
	}
}

func (rt *Runtime) markOfflineStudents(studentIDs []string) {
	for _, studentID := range studentIDs {
		rt.resetStudentDecoder(studentID + ":monitor")
		rt.resetStudentDecoder(studentID + ":remote")
		rt.resetStudentDecoder(studentID + ":demo")
	}
	if len(studentIDs) > 0 && rt.App != nil {
		rt.App.Invalidate()
	}
}

// resyncCheckInState restores what a restarted or reconnecting client lost: a
// student who already checked in gets their identity back, one still waiting in
// an active round gets the check-in window and roster again.
func (rt *Runtime) resyncCheckInState(sess core.Session, st core.StudentInfo) {
	checkedIn := st.CheckedIn && (st.Name != "" || st.StudentNo != "")
	if !checkedIn && !rt.App.CheckInActive() {
		return
	}
	payload := map[string]any{"channel": rt.channel, "roster": rt.App.RosterEntries()}
	if checkedIn {
		payload["checked_in"] = true
		payload["name"] = st.Name
		payload["student_no"] = st.StudentNo
		payload["class_name"] = st.ClassName
	}
	env, err := protocol.NewEnvelope(protocol.MsgCheckInStart, rt.teacherID, payload)
	if err != nil {
		return
	}
	env.Channel = rt.channel
	env.Timestamp = time.Now().UnixMilli()
	_ = sess.SendEnvelope(env)
}
