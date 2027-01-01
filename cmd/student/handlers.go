package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"time"

	"nexlab/internal/control"
	"nexlab/internal/core"
	"nexlab/internal/guard"
	"nexlab/internal/protocol"
	"nexlab/internal/remoteexec"
	"nexlab/internal/transport"
	"nexlab/internal/ui/student"
)

func theatreStreamURL(raw, peer string) string {
	stream, err := url.Parse(raw)
	if err != nil || stream.Path != "/matrixclass/theatre" || stream.Port() != "39103" || stream.Scheme != "http" {
		return raw
	}
	host, _, err := net.SplitHostPort(peer)
	if err != nil || host == "" {
		return raw
	}
	stream.Host = net.JoinHostPort(host, stream.Port())
	return stream.String()
}

func (rt *Runtime) stopTheatreRelay() {
	rt.theatreMu.Lock()
	defer rt.theatreMu.Unlock()
	if rt.closeTheatre != nil {
		rt.closeTheatre()
		rt.closeTheatre = nil
		rt.theatreURL = ""
		rt.theatreSession = ""
	}
}

func (rt *Runtime) resolveTheatreStream(sess core.Session, state core.TheatreState) string {
	if state.Stopped || !state.SessionStream {
		rt.stopTheatreRelay()
		return theatreStreamURL(state.StreamURL, sess.RemoteAddr())
	}
	rt.theatreMu.Lock()
	defer rt.theatreMu.Unlock()
	if rt.theatreSession == sess.ID() && rt.theatreURL != "" {
		return rt.theatreURL
	}
	if rt.closeTheatre != nil {
		rt.closeTheatre()
		rt.closeTheatre = nil
		rt.theatreURL = ""
		rt.theatreSession = ""
	}
	url, stop, err := transport.StartTheatreRelay(sess)
	if err != nil {
		log.Printf("theatre relay unavailable: %v", err)
		return theatreStreamURL(state.StreamURL, sess.RemoteAddr())
	}
	rt.theatreSession, rt.theatreURL, rt.closeTheatre = sess.ID(), url, stop
	return url
}

func (rt *Runtime) applyClassroomPolicy(rule core.PolicyRule) core.PolicyResult {
	if err := rt.Control.ApplyPolicy(rule); err != nil {
		return core.PolicyResult{Status: "failed"}
	}
	rt.syncGuardConfig(rule)
	// Per-student "禁止上网" from the teacher's context menu: the filter proxy
	// refuses every domain, and on Windows the system proxy is pointed at it
	// so browsers cannot bypass by ignoring the class rule.
	if rule.BlockInternet {
		if _, err := rt.Control.StartDomainProxy(core.ClassroomProxyAddr); err != nil {
			return core.PolicyResult{Status: "proxy_unavailable"}
		}
		err := control.SetBlockProxy(rt.DataDir, core.ClassroomProxyAddr)
		switch {
		case err == nil:
			return core.PolicyResult{Status: "blocked"}
		case errors.Is(err, control.ErrProxyControlUnsupported):
			// Only the local proxy is active (non-Windows); the teacher UI
			// reports "已禁网（仅代理）" instead of claiming the machine is
			// offline.
			return core.PolicyResult{Status: "blocked_proxy"}
		default:
			log.Printf("block internet: set system proxy: %v", err)
			return core.PolicyResult{Status: "failed"}
		}
	}
	if control.BlockProxyActive(rt.DataDir) {
		if err := control.RestoreBlockProxy(rt.DataDir); err != nil {
			log.Printf("block internet: restore system proxy: %v", err)
			return core.PolicyResult{Status: "failed"}
		}
	}
	if rule.Mode != "off" && (len(rule.BlockedDomains) > 0 || rule.Mode == "whitelist" && len(rule.AllowedDomains) > 0) {
		if _, err := rt.Control.StartDomainProxy(core.ClassroomProxyAddr); err != nil {
			return core.PolicyResult{Status: "proxy_unavailable"}
		}
		return core.PolicyResult{Status: "proxy"}
	}
	return core.PolicyResult{Status: "ok"}
}

// syncGuardConfig 把教师下发的守护选项写入 guard/config.json，供
// 学生端内嵌看门狗（matrixclass-student -watchdog / -service run）判定
// 重启策略时读取（运行中也会重新读取该文件）。
// 其它本机已配置的字段（如 reboot_on_give_up）原样保留。
func (rt *Runtime) syncGuardConfig(rule core.PolicyRule) {
	if rt.DataDir == "" {
		return
	}
	path := guard.DefaultConfigPath(rt.DataDir)
	cfg := guard.LoadFileConfig(path)
	cfg.RestartOnGiveUp = rule.RestartOnGiveUp
	if err := guard.SaveFileConfig(path, cfg); err != nil {
		log.Printf("guard config: %v", err)
	}
}

// sendRegistration announces this machine to the teacher with its current
// device name; it is re-sent when the teacher renames the machine.
func (rt *Runtime) sendRegistration(sess core.Session, mac string) {
	channel := rt.App.Channel()
	env, err := protocol.NewEnvelope(protocol.MsgStudentRegister, rt.studentID, core.StudentInfo{
		ID:          rt.studentID,
		StudentNo:   rt.studentNo,
		MachineName: rt.App.MachineName(),
		MAC:         mac,
		Channel:     channel,
		Status:      core.StatusOnline,
	})
	if err == nil {
		env.Channel = channel
		env.Timestamp = time.Now().UnixMilli()
		if err := sess.SendEnvelope(env); err != nil {
			log.Printf("student registration failed: %v", err)
			_ = sess.Close()
		}
	}
}

func (rt *Runtime) wireHandlers() {
	rt.Transport.OnSession(func(sess core.Session) {
		rt.stopMonitorStream()
		rt.App.SetMonitoring(false)
		rt.Files.SetTeacherSession(sess)
		channel := rt.App.Channel()
		mac := transport.WakeMAC(rt.Transport.NetworkStatus().LocalAddress, sess.RemoteAddr(), rt.Transport.NetworkConfig())
		if mac == "" {
			log.Printf("wake: no matching classroom adapter; MAC unavailable")
		}
		rt.App.SetStatusNote("已连接频道: " + channel)
		rt.goLifecycle(func(ctx context.Context) { rt.acceptFileStreams(ctx, sess) })
		rt.sendRegistration(sess, mac)
	})

	rt.Transport.OnMulticastData(func(data []byte) {
		rt.streamMu.Lock()
		isDemoSrc := rt.demoActive
		rt.streamMu.Unlock()
		if isDemoSrc {
			return
		}
		cp := make([]byte, len(data))
		copy(cp, data)
		enqueueLatestFrame(rt.bcastDecodeCh, cp)
	})

	rt.Transport.OnEnvelope(func(sess core.Session, env protocol.Envelope) {
		switch env.Type {
		case protocol.MsgPing:
			rt.Control.NotifyTeacherHeartbeat()
			pong, err := protocol.NewEnvelope(protocol.MsgPong, rt.studentID, json.RawMessage(env.Payload))
			if err == nil {
				pong.Channel = rt.App.Channel()
				pong.Timestamp = time.Now().UnixMilli()
				_ = sess.SendEnvelope(pong)
			}
			// Ping is the only recurring tick: report the current link speed so
			// the teacher card follows a cable/negotiation change.
			if speed, err := protocol.NewEnvelope(protocol.MsgLinkSpeed, rt.studentID, map[string]int{
				"mbps": linkSpeedMbps(rt.Transport.NetworkStatus().LocalAddress, sess.RemoteAddr()),
			}); err == nil {
				speed.Channel = rt.App.Channel()
				speed.Timestamp = time.Now().UnixMilli()
				_ = sess.SendEnvelope(speed)
			}
		case protocol.MsgBroadcastStart:
			var cfg core.BroadcastConfig
			_ = json.Unmarshal(env.Payload, &cfg)
			rt.App.StartBroadcastWithConfig(cfg)
		case protocol.MsgBroadcastStop:
			rt.App.StopBroadcast()
		case protocol.MsgBroadcastStatus:
			var h core.BroadcastHealth
			if json.Unmarshal(env.Payload, &h) == nil {
				rt.App.SetBroadcastHealth(h)
			}
		case protocol.MsgVoiceControl:
			var req struct {
				Enabled bool `json:"enabled"`
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				if req.Enabled {
					rt.App.SetStatusNote("教师端语音广播进行中")
				} else {
					rt.App.SetStatusNote("已连接频道: " + rt.App.Channel())
				}
			}
		case protocol.MsgTheatreControl:
			var ts core.TheatreState
			if json.Unmarshal(env.Payload, &ts) == nil {
				ts.StreamURL = rt.resolveTheatreStream(sess, ts)
				rt.App.SetTheatreState(ts)
			}
		case protocol.MsgAudioFrame:
			var encoded []byte
			if json.Unmarshal(env.Payload, &encoded) == nil && len(encoded) > 0 {
				if af, err := rt.Media.DecodeAudioFrame(encoded); err == nil {
					_ = rt.Media.PlayAudioFrame(af)
				}
			}
		case protocol.MsgMonitorControl:
			var req struct {
				Active bool `json:"active"`
				core.MonitorConfig
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				if len(req.TargetIDs) > 0 && !containsID(req.TargetIDs, rt.studentID) {
					return
				}
				if req.Active && req.FPS > 0 {
					w, h := req.Width, req.Height
					if w <= 0 {
						w = 320
					}
					if h <= 0 {
						h = 180
					}
					rt.startMonitorStreamWithReset(w, h, req.FPS, req.Quality, req.Reset)
					rt.App.SetMonitoring(true)
				} else {
					rt.stopMonitorStream()
					rt.App.SetMonitoring(false)
				}
			}
		case protocol.MsgRemoteControlReq:
			var req struct {
				StudentID string `json:"student_id"`
				Enabled   bool   `json:"enabled"`
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				if req.StudentID != "" && req.StudentID != rt.studentID {
					return
				}
				rt.App.SetRemoteControlled(req.Enabled)
				if req.Enabled {
					rt.startRemoteStream()
				} else {
					rt.stopRemoteStream()
				}
			}
		case protocol.MsgStudentDemoReq:
			var req struct {
				Active    bool   `json:"active"`
				StudentID string `json:"student_id"`
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				if req.StudentID != "" && req.StudentID != rt.studentID {
					return
				}
				if req.Active {
					rt.startDemoStream()
					rt.App.SetStatusNote("正在向全班进行学生演示")
				} else {
					rt.stopDemoStream()
					rt.App.SetStatusNote("学生演示已结束")
				}
			}
		case protocol.MsgHandClear:
			rt.App.SetHandRaised(false)
			rt.App.SetStatusNote("教师已批准您的举手演示")
		case protocol.MsgScreenLock:
			var req struct {
				Locked  bool   `json:"locked"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(env.Payload, &req); err == nil {
				rt.App.SetLocked(req.Locked, req.Message)
			}
		case protocol.MsgPolicySync:
			var rule core.PolicyRule
			result := core.PolicyResult{Status: "failed"}
			if json.Unmarshal(env.Payload, &rule) == nil && (rule.Mode == "blacklist" || rule.Mode == "whitelist" || rule.Mode == "off") {
				result = rt.applyClassroomPolicy(rule)
			}
			if reply, err := protocol.NewEnvelope(protocol.MsgPolicyResult, rt.studentID, result); err == nil && env.RequestID != "" {
				reply.RequestID, reply.Channel, reply.Timestamp = env.RequestID, env.Channel, time.Now().UnixMilli()
				_ = sess.SendEnvelope(reply)
			}
		case protocol.MsgExitPasswordReset:
			var req struct {
				Password string `json:"password"`
			}
			_ = json.Unmarshal(env.Payload, &req)
			if req.Password == "" {
				rt.App.ResetExitPassword()
			} else if err := rt.App.SetExitPassword(req.Password); err != nil {
				rt.App.SetStatusNote("修改管理密码失败: " + err.Error())
			} else {
				rt.App.SetStatusNote("教师已修改学生端管理密码")
			}
		case protocol.MsgDeviceRename:
			var req struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				if err := rt.App.SetDeviceName(req.Name); err != nil {
					rt.App.SetStatusNote("修改设备名称失败: " + err.Error())
				} else {
					rt.App.SetStatusNote("教师已修改设备名称为: " + rt.App.MachineName())
					mac := transport.WakeMAC(rt.Transport.NetworkStatus().LocalAddress, sess.RemoteAddr(), rt.Transport.NetworkConfig())
					rt.sendRegistration(sess, mac)
					rt.App.Invalidate()
				}
			}
		case protocol.MsgStudentNetworkConfig:
			var cfg transport.NetworkConfig
			if json.Unmarshal(env.Payload, &cfg) == nil {
				cfg.TeacherIP = rt.Transport.NetworkConfig().TeacherIP
				if err := rt.App.ApplyNetworkConfig(cfg); err != nil {
					rt.App.SetStatusNote("网络参数无效: " + err.Error())
				}
			}
		case protocol.MsgPowerCommand:
			var cmd core.PowerCommand
			if err := json.Unmarshal(env.Payload, &cmd); err == nil {
				_ = rt.Control.ExecutePower(cmd)
			}
		case protocol.MsgClosePrograms:
			var req core.CloseProgramsRequest
			_ = json.Unmarshal(env.Payload, &req)
			result, err := rt.Control.ClosePrograms(req.Only, req.Keep)
			if err != nil {
				log.Printf("close programs: %v", err)
			}
			if reply, rerr := protocol.NewEnvelope(protocol.MsgCloseProgramsOK, rt.studentID, result); rerr == nil && env.RequestID != "" {
				reply.RequestID, reply.Channel, reply.Timestamp = env.RequestID, env.Channel, time.Now().UnixMilli()
				_ = sess.SendEnvelope(reply)
			}
			rt.App.SetStatusNote(fmt.Sprintf("教师已关闭本机 %d 个程序", len(result.Closed)))
		case protocol.MsgProgramListReq:
			programs, err := rt.Control.ListPrograms()
			if err != nil {
				log.Printf("list programs: %v", err)
				programs = nil
			}
			if reply, rerr := protocol.NewEnvelope(protocol.MsgProgramListResp, rt.studentID, programs); rerr == nil {
				reply.RequestID, reply.Channel, reply.Timestamp = env.RequestID, env.Channel, time.Now().UnixMilli()
				_ = sess.SendEnvelope(reply)
			}
		case protocol.MsgRemoteInputEvent:
			var ev core.RemoteInputEvent
			if err := json.Unmarshal(env.Payload, &ev); err == nil {
				_ = rt.Control.InjectInput(ev)
			}
		case protocol.MsgCheckInStart:
			var req struct {
				Roster    []core.RosterEntry `json:"roster"`
				CheckedIn bool               `json:"checked_in"`
				Name      string             `json:"name"`
				StudentNo string             `json:"student_no"`
				ClassName string             `json:"class_name"`
			}
			if err := json.Unmarshal(env.Payload, &req); err == nil {
				rt.App.SetCheckInRoster(req.Roster)
				// The teacher re-sends the checked-in identity to a client that
				// restarted; there is nothing left to fill in.
				if req.CheckedIn {
					rt.App.RestoreCheckIn(req.ClassName, req.Name, req.StudentNo)
					break
				}
			}
			rt.App.OpenMode(student.ModeCheckIn)
		case protocol.MsgClassDismiss:
			rt.App.DismissClass()
		case protocol.MsgExamPublish:
			var paper core.ExamPaper
			if err := json.Unmarshal(env.Payload, &paper); err == nil {
				rt.Exam.PublishPaper(paper)
				if active := rt.Exam.GetActivePaper(); active != nil {
					rt.App.HandleExamPublished(*active)
				} else {
					rt.App.OpenMode(student.ModeExam)
				}
			}
		case protocol.MsgExamResult:
			var result core.ExamSubmission
			if err := json.Unmarshal(env.Payload, &result); err == nil {
				rt.App.HandleExamResult(result)
			}
		case protocol.MsgExamRejected:
			var rej core.ExamRejection
			if err := json.Unmarshal(env.Payload, &rej); err == nil {
				rt.App.HandleExamRejected(rej)
			}
		case protocol.MsgExamReopen:
			var req struct {
				PaperID string `json:"paper_id"`
			}
			if err := json.Unmarshal(env.Payload, &req); err == nil {
				rt.App.ReopenExam(req.PaperID)
			}
		case protocol.MsgHomeworkCollectStart:
			rt.App.OpenHomeworkSubmitWindow()
		case protocol.MsgHomeworkCollectEnd:
			rt.App.CloseHomeworkSubmitWindow()
		case protocol.MsgChat:
			var msg core.ChatMessage
			if err := json.Unmarshal(env.Payload, &msg); err == nil {
				rt.Classroom.AddChat(msg)
				rt.App.ShowTeacherNotice(msg.Sender, msg.Text)
				rt.App.Invalidate()
			}
		case protocol.MsgRemoteAppListReq:
			rt.sendRemoteEnvelope(sess, protocol.MsgRemoteAppListResp, env.RequestID, rt.Remote.ListApplications())
		case protocol.MsgRemoteAppLaunch:
			var req remoteexec.AppLaunchRequest
			if json.Unmarshal(env.Payload, &req) == nil {
				rt.App.SetStatusNote("教师请求启动程序")
				result := rt.Remote.LaunchApp(context.Background(), req, rt.Remote.ListApplications())
				rt.sendRemoteEnvelope(sess, protocol.MsgRemoteAppResult, env.RequestID, result)
			}
		case protocol.MsgRemoteCommandStart:
			var req remoteexec.CommandRequest
			if json.Unmarshal(env.Payload, &req) == nil {
				rt.startRemoteCommand(sess, req)
			}
		case protocol.MsgRemoteCommandCancel:
			requestID := env.RequestID
			if requestID == "" {
				var req struct {
					RequestID string `json:"request_id"`
				}
				if json.Unmarshal(env.Payload, &req) == nil {
					requestID = req.RequestID
				}
			}
			rt.remoteMu.Lock()
			task, ok := rt.remoteTasks[requestID]
			rt.remoteMu.Unlock()
			if ok && task.Cancel != nil {
				task.Cancel()
			}
		}
	})
}

func (rt *Runtime) sendRemoteEnvelope(sess core.Session, msgType protocol.MsgType, requestID string, payload any) {
	if sess == nil {
		return
	}
	env, err := protocol.NewEnvelope(msgType, rt.studentID, payload)
	if err != nil {
		return
	}
	env.RequestID = requestID
	env.Channel = rt.App.Channel()
	env.Timestamp = time.Now().UnixMilli()
	_ = sess.SendEnvelope(env)
}

func (rt *Runtime) startRemoteCommand(sess core.Session, req remoteexec.CommandRequest) {
	rt.App.SetStatusNote("教师正在执行远程命令")
	rt.lifecycleMu.Lock()
	if rt.lifecycleCtx == nil || rt.lifecycleClosed {
		rt.lifecycleMu.Unlock()
		return
	}
	lifecycleCtx := rt.lifecycleCtx
	rt.lifecycleMu.Unlock()
	task, err := rt.Remote.StartCommand(lifecycleCtx, req, func(output remoteexec.CommandOutput) {
		rt.sendRemoteEnvelope(sess, protocol.MsgRemoteCommandOutput, req.RequestID, output)
	})
	if err != nil {
		rt.sendRemoteEnvelope(sess, protocol.MsgRemoteCommandResult, req.RequestID, remoteexec.CommandResult{
			RequestID:  req.RequestID,
			Status:     "rejected",
			Error:      err.Error(),
			ExitCode:   -1,
			StartedAt:  time.Now(),
			FinishedAt: time.Now(),
		})
		return
	}
	rt.remoteMu.Lock()
	rt.remoteTasks[req.RequestID] = task
	rt.remoteMu.Unlock()
	rt.goLifecycle(func(ctx context.Context) {
		result := <-task.Result
		rt.remoteMu.Lock()
		delete(rt.remoteTasks, req.RequestID)
		rt.remoteMu.Unlock()
		rt.sendRemoteEnvelope(sess, protocol.MsgRemoteCommandResult, req.RequestID, result)
	})
}

func containsID(ids []string, target string) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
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
		if kind == protocol.StreamFile {
			rt.goLifecycle(func(taskCtx context.Context) {
				_ = rt.Files.HandleStream(taskCtx, stream)
				rt.App.Invalidate()
			})
		} else {
			_ = stream.Close()
		}
	}
}
