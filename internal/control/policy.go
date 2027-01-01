package control

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"nexlab/internal/core"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	PolicyModeBlacklist = "blacklist"
	PolicyModeWhitelist = "whitelist"
	PolicyModeOff       = "off"

	hostsMarkerBegin = "# BEGIN NEXLAB POLICY"
	hostsMarkerEnd   = "# END NEXLAB POLICY"
)

var (
	ErrDomainBlocked = errors.New("control: domain blocked by classroom policy")
)

type ProcessInfo struct {
	PID  uint32
	Name string
	// Path is the full executable path when the platform can supply it
	// (Windows: QueryFullProcessImageName, Linux: /proc/<pid>/exe, macOS: ps).
	// Policy entries containing a path separator are matched against it.
	Path string
}

type ProcessInspector interface {
	ListProcesses() ([]ProcessInfo, error)
	TerminateProcess(pid uint32) error
}

type PolicyViolation struct {
	Kind      string    `json:"kind"`
	Target    string    `json:"target"`
	PID       uint32    `json:"pid,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

type PolicyOptions struct {
	Inspector    ProcessInspector
	PollInterval time.Duration
	SelfPID      uint32
	Protected    []string
	HostsPath    string
	HostsDryRun  bool
	OnViolation  func(PolicyViolation)
	DialTimeout  time.Duration
	// VerifySignature overrides the platform Authenticode check (tests).
	VerifySignature SignatureVerifier
}

type PolicyEnforcer struct {
	mu           sync.RWMutex
	rule         core.PolicyRule
	inspector    ProcessInspector
	pollInterval time.Duration
	selfPID      uint32
	protected    map[string]struct{}
	protGlobs    []string
	hostsPath    string
	hostsDryRun  bool
	onViolation  func(PolicyViolation)
	dialTimeout  time.Duration
	verifySig    SignatureVerifier

	sigMu    sync.Mutex
	sigCache map[string]signatureCacheEntry

	cancelMonitor context.CancelFunc
	monitorWG     sync.WaitGroup

	proxyMu     sync.Mutex
	proxyServer *http.Server
	proxyLn     net.Listener
}

// defaultProtectedProcesses combines the cross-platform list with the
// per-platform session/system process list (platformProtectedProcesses).
// Entries may be glob patterns (e.g. "gsd-*").
var defaultProtectedProcesses = append(append([]string(nil), commonProtectedProcesses...), platformProtectedProcesses...)

func NewPolicyEnforcer(opts PolicyOptions) *PolicyEnforcer {
	inspector := opts.Inspector
	if inspector == nil {
		inspector = newPlatformProcessInspector()
	}
	pollInterval := opts.PollInterval
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	selfPID := opts.SelfPID
	if selfPID == 0 {
		selfPID = uint32(os.Getpid())
	}
	dialTimeout := opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	protected := make(map[string]struct{}, len(defaultProtectedProcesses)+len(opts.Protected)+1)
	var protGlobs []string
	addProtected := func(name string) {
		norm := normalizeAppName(name)
		if norm == "" || norm == "." {
			return
		}
		if strings.ContainsAny(norm, "*?[") {
			protGlobs = append(protGlobs, norm)
			return
		}
		protected[norm] = struct{}{}
	}
	for _, name := range defaultProtectedProcesses {
		addProtected(name)
	}
	if exe, err := os.Executable(); err == nil {
		addProtected(exe)
	}
	for _, name := range opts.Protected {
		addProtected(name)
	}
	verifySig := opts.VerifySignature
	if verifySig == nil {
		verifySig = verifyExecutable
	}
	return &PolicyEnforcer{
		inspector:    inspector,
		pollInterval: pollInterval,
		selfPID:      selfPID,
		protected:    protected,
		protGlobs:    protGlobs,
		hostsPath:    opts.HostsPath,
		hostsDryRun:  opts.HostsDryRun,
		onViolation:  opts.OnViolation,
		dialTimeout:  dialTimeout,
		verifySig:    verifySig,
		sigCache:     make(map[string]signatureCacheEntry),
	}
}

func (p *PolicyEnforcer) ApplyRule(rule core.PolicyRule) error {
	normalized := normalizeRule(rule)
	p.mu.Lock()
	p.rule = normalized
	hostsPath := p.hostsPath
	dryRun := p.hostsDryRun
	p.mu.Unlock()

	if hostsPath != "" {
		if _, err := ApplyHostsBlock(hostsPath, normalized.BlockedDomains, dryRun); err != nil {
			return err
		}
	}
	return nil
}

func (p *PolicyEnforcer) Rule() core.PolicyRule {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneRule(p.rule)
}

func (p *PolicyEnforcer) EnforceProcessesOnce() ([]ProcessInfo, error) {
	p.mu.RLock()
	rule := cloneRule(p.rule)
	inspector := p.inspector
	selfPID := p.selfPID
	protected := p.protected
	protGlobs := p.protGlobs
	onViolation := p.onViolation
	p.mu.RUnlock()

	if rule.Mode == "" || rule.Mode == PolicyModeOff {
		return nil, nil
	}
	if rule.Mode == PolicyModeBlacklist && len(rule.BlockedApps) == 0 {
		return nil, nil
	}
	if rule.Mode == PolicyModeWhitelist && len(rule.AllowedApps) == 0 {
		return nil, nil
	}

	procs, err := inspector.ListProcesses()
	if err != nil {
		return nil, err
	}

	var terminated []ProcessInfo
	var errs []error
	for _, proc := range procs {
		if proc.PID == 0 || proc.PID == selfPID {
			continue
		}
		if isProtectedProcessName(proc.Name, protected, protGlobs) {
			continue
		}
		if !p.isBlocked(proc, rule) {
			continue
		}
		if err := inspector.TerminateProcess(proc.PID); err != nil {
			// A process owned by another account (SYSTEM services, etc.) cannot
			// be terminated by the student user; that is not a policy failure.
			if errors.Is(err, os.ErrPermission) {
				continue
			}
			errs = append(errs, fmt.Errorf("terminate %s (pid=%d): %w", proc.Name, proc.PID, err))
			continue
		}
		terminated = append(terminated, proc)
		if onViolation != nil {
			onViolation(PolicyViolation{
				Kind:      "process",
				Target:    proc.Name,
				PID:       proc.PID,
				Timestamp: time.Now(),
			})
		}
	}
	return terminated, errors.Join(errs...)
}

// ListPrograms returns the programs a teacher could close: processes that own
// a visible window, one entry per name, without the protected ones and this
// client.
func (p *PolicyEnforcer) ListPrograms() ([]core.ProgramInfo, error) {
	p.mu.RLock()
	inspector := p.inspector
	selfPID := p.selfPID
	protected := p.protected
	protGlobs := p.protGlobs
	p.mu.RUnlock()

	procs, err := inspector.ListProcesses()
	if err != nil {
		return nil, err
	}
	windowed := visibleProgramPIDs()
	seen := make(map[string]bool, len(procs))
	var out []core.ProgramInfo
	for _, proc := range procs {
		if proc.PID == 0 || proc.PID == selfPID || proc.Name == "" {
			continue
		}
		if windowed != nil && !windowed[proc.PID] {
			continue
		}
		if isProtectedProcessName(proc.Name, protected, protGlobs) {
			continue
		}
		key := normalizeAppName(proc.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, core.ProgramInfo{Name: proc.Name, Path: proc.Path})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ClosePrograms closes running programs: only names the ones to close (empty =
// every program but keep), keep lists exceptions. Both use the policy's
// name/path patterns, and protected processes (system, shell, this client) are
// never closed. Each program is asked to close first and force-terminated when
// it is still running after closeGracePeriod, so a class cleanup does not leave
// "save changes?" dialogs behind. It returns what was closed and what another
// account owns.
func (p *PolicyEnforcer) ClosePrograms(only, keep []string) ([]ProcessInfo, []ProcessInfo, error) {
	p.mu.RLock()
	inspector := p.inspector
	selfPID := p.selfPID
	protected := p.protected
	protGlobs := p.protGlobs
	p.mu.RUnlock()

	procs, err := inspector.ListProcesses()
	if err != nil {
		return nil, nil, err
	}
	// On Windows only the programs the student can see (a visible, titled
	// window) are closed; services, tray agents and input methods stay.
	windowed := visibleProgramPIDs()
	onlyRule := core.PolicyRule{AllowedApps: only}
	keepRule := core.PolicyRule{AllowedApps: keep}
	var targets []ProcessInfo
	for _, proc := range procs {
		if proc.PID == 0 || proc.PID == selfPID || proc.Name == "" {
			continue
		}
		if windowed != nil && !windowed[proc.PID] {
			continue
		}
		if isProtectedProcessName(proc.Name, protected, protGlobs) {
			continue
		}
		if len(only) > 0 && !processAllowedByPattern(proc, onlyRule) {
			continue
		}
		if processAllowedByPattern(proc, keepRule) {
			continue
		}
		targets = append(targets, proc)
	}
	if len(targets) == 0 {
		return nil, nil, nil
	}
	for _, proc := range targets {
		requestClose(proc.PID)
	}
	time.Sleep(closeGracePeriod)

	// Programs that honoured WM_CLOSE are gone from the second listing; only
	// what is still there needs terminating, and counting it this way keeps
	// "already exited" out of the error path.
	remaining := map[uint32]bool{}
	if after, err := inspector.ListProcesses(); err == nil {
		for _, proc := range after {
			remaining[proc.PID] = true
		}
	}
	var closed, failed []ProcessInfo
	var errs []error
	for _, proc := range targets {
		if !remaining[proc.PID] {
			closed = append(closed, proc)
			continue
		}
		err := inspector.TerminateProcess(proc.PID)
		switch {
		case err == nil:
			closed = append(closed, proc)
		case errors.Is(err, os.ErrPermission):
			failed = append(failed, proc)
		default:
			errs = append(errs, fmt.Errorf("terminate %s (pid=%d): %w", proc.Name, proc.PID, err))
		}
	}
	return closed, failed, errors.Join(errs...)
}

func (p *PolicyEnforcer) StartMonitor(ctx context.Context) {
	p.StopMonitor()

	monCtx, cancel := context.WithCancel(ctx)
	p.mu.Lock()
	p.cancelMonitor = cancel
	interval := p.pollInterval
	p.mu.Unlock()

	p.monitorWG.Add(1)
	go func() {
		defer p.monitorWG.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-monCtx.Done():
				return
			case <-ticker.C:
				_, _ = p.EnforceProcessesOnce()
			}
		}
	}()
}

func (p *PolicyEnforcer) StopMonitor() {
	p.mu.Lock()
	cancel := p.cancelMonitor
	p.cancelMonitor = nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
		p.monitorWG.Wait()
	}
}

func (p *PolicyEnforcer) StartDomainProxy(addr string) (string, error) {
	p.proxyMu.Lock()
	defer p.proxyMu.Unlock()
	if p.proxyServer != nil {
		return p.proxyLn.Addr().String(), nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	srv := &http.Server{
		Handler:           p.ProxyHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	p.proxyLn = ln
	p.proxyServer = srv
	go func() {
		_ = srv.Serve(ln)
	}()
	return ln.Addr().String(), nil
}

func (p *PolicyEnforcer) StopDomainProxy(ctx context.Context) error {
	p.proxyMu.Lock()
	srv := p.proxyServer
	p.proxyServer = nil
	p.proxyLn = nil
	p.proxyMu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

func (p *PolicyEnforcer) Close() error {
	p.StopMonitor()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return p.StopDomainProxy(ctx)
}

func (p *PolicyEnforcer) IsDomainAllowed(host string) bool {
	p.mu.RLock()
	rule := p.rule
	p.mu.RUnlock()
	return CheckDomainAllowed(host, rule)
}

func (p *PolicyEnforcer) ProxyHandler() http.Handler {
	transport := &http.Transport{
		DialContext: (&net.Dialer{Timeout: p.dialTimeout}).DialContext,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHost := extractTargetHost(r)
		if !p.IsDomainAllowed(targetHost) {
			if p.onViolation != nil {
				p.onViolation(PolicyViolation{
					Kind:      "domain",
					Target:    targetHost,
					Timestamp: time.Now(),
				})
			}
			http.Error(w, "Forbidden by classroom policy", http.StatusForbidden)
			return
		}

		if r.Method == http.MethodConnect {
			p.handleConnect(w, r)
			return
		}

		outReq := r.Clone(r.Context())
		outReq.RequestURI = ""
		if outReq.URL.Scheme == "" {
			outReq.URL.Scheme = "http"
		}
		if outReq.URL.Host == "" {
			outReq.URL.Host = r.Host
		}
		removeHopByHopHeaders(outReq.Header)

		resp, err := transport.RoundTrip(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		removeHopByHopHeaders(resp.Header)
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})
}

func (p *PolicyEnforcer) handleConnect(w http.ResponseWriter, r *http.Request) {
	targetAddr := r.Host
	if targetAddr == "" {
		targetAddr = r.URL.Host
	}
	if !strings.Contains(targetAddr, ":") {
		targetAddr += ":443"
	}
	upstream, err := net.DialTimeout("tcp", targetAddr, p.dialTimeout)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		upstream.Close()
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, bufRW, err := hj.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		clientConn.Close()
		upstream.Close()
		return
	}
	if bufRW != nil && bufRW.Reader.Buffered() > 0 {
		buffered, _ := bufRW.Peek(bufRW.Reader.Buffered())
		if len(buffered) > 0 {
			_, _ = upstream.Write(buffered)
		}
	}
	go func() {
		_, _ = io.Copy(upstream, clientConn)
		upstream.Close()
	}()
	go func() {
		_, _ = io.Copy(clientConn, upstream)
		clientConn.Close()
	}()
}

func isProtectedProcessName(name string, protected map[string]struct{}, globs []string) bool {
	norm := normalizeAppName(name)
	if _, ok := protected[norm]; ok {
		return true
	}
	if _, ok := protected[strings.TrimSuffix(norm, ".exe")]; ok {
		return true
	}
	for _, pattern := range globs {
		if matched, err := filepath.Match(pattern, norm); err == nil && matched {
			return true
		}
	}
	return false
}

// IsProcessBlocked keeps the name-only entry point used by older callers.
// Process entries that contain a path separator need the full path and go
// through IsProcessBlockedInfo.
func IsProcessBlocked(procName string, rule core.PolicyRule) bool {
	return processBlocked(ProcessInfo{Name: procName}, rule)
}

// IsProcessBlockedInfo reports whether a process violates the rule's app list,
// using its full path when the rule names one.
func IsProcessBlockedInfo(proc ProcessInfo, rule core.PolicyRule) bool {
	return processBlocked(proc, rule)
}

func processBlocked(proc ProcessInfo, rule core.PolicyRule) bool {
	mode := strings.ToLower(strings.TrimSpace(rule.Mode))
	switch mode {
	case "", PolicyModeOff:
		return false
	case PolicyModeBlacklist:
		for _, blocked := range rule.BlockedApps {
			if matchAppPattern(proc, blocked) {
				return true
			}
		}
		return false
	case PolicyModeWhitelist:
		if len(rule.AllowedApps) == 0 {
			return false
		}
		return !processAllowedByPattern(proc, rule)
	default:
		return false
	}
}

func processAllowedByPattern(proc ProcessInfo, rule core.PolicyRule) bool {
	for _, allowed := range rule.AllowedApps {
		if matchAppPattern(proc, allowed) {
			return true
		}
	}
	return false
}

func CheckDomainAllowed(host string, rule core.PolicyRule) bool {
	norm := normalizeDomain(host)
	if norm == "" {
		return false
	}
	// Per-student "禁止上网" blocks every domain regardless of the class rule.
	if rule.BlockInternet {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(rule.Mode))
	switch mode {
	case "", PolicyModeOff:
		return true
	case PolicyModeBlacklist:
		for _, blocked := range rule.BlockedDomains {
			if matchDomainPattern(norm, blocked) {
				return false
			}
		}
		return true
	case PolicyModeWhitelist:
		for _, blocked := range rule.BlockedDomains {
			if matchDomainPattern(norm, blocked) {
				return false
			}
		}
		if len(rule.AllowedDomains) == 0 {
			return true
		}
		for _, allowed := range rule.AllowedDomains {
			if matchDomainPattern(norm, allowed) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func RenderHostsBlock(existingContent string, blockedDomains []string) string {
	var kept []string
	scanner := bufio.NewScanner(strings.NewReader(existingContent))
	inBlock := false
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == hostsMarkerBegin {
			inBlock = true
			continue
		}
		if trimmed == hostsMarkerEnd {
			inBlock = false
			continue
		}
		if !inBlock {
			kept = append(kept, line)
		}
	}
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}

	cleanedDomains := make([]string, 0, len(blockedDomains))
	seen := make(map[string]struct{}, len(blockedDomains))
	for _, d := range blockedDomains {
		nd := normalizeDomain(d)
		nd = strings.TrimPrefix(nd, "*.")
		if nd == "" {
			continue
		}
		if _, ok := seen[nd]; ok {
			continue
		}
		seen[nd] = struct{}{}
		cleanedDomains = append(cleanedDomains, nd)
	}

	var sb strings.Builder
	for _, line := range kept {
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	if len(cleanedDomains) > 0 {
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(hostsMarkerBegin)
		sb.WriteByte('\n')
		for _, d := range cleanedDomains {
			sb.WriteString("0.0.0.0 ")
			sb.WriteString(d)
			sb.WriteByte('\n')
		}
		sb.WriteString(hostsMarkerEnd)
		sb.WriteByte('\n')
	}
	return sb.String()
}

func ApplyHostsBlock(hostsPath string, blockedDomains []string, dryRun bool) (string, error) {
	var existing string
	raw, err := os.ReadFile(hostsPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err == nil {
		existing = string(raw)
	}
	rendered := RenderHostsBlock(existing, blockedDomains)
	if dryRun {
		return rendered, nil
	}
	if err := os.MkdirAll(filepath.Dir(hostsPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(hostsPath, []byte(rendered), 0o644); err != nil {
		return "", err
	}
	return rendered, nil
}

func normalizeAppName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.Trim(n, `"`)
	n = strings.ReplaceAll(n, `\`, "/")
	return path.Base(n)
}

// isPathPattern reports whether a policy entry names a location rather than a
// bare executable name. Bare names keep the historical "any folder" meaning.
func isPathPattern(pattern string) bool {
	return strings.ContainsAny(strings.TrimSpace(pattern), `/\`)
}

// normalizePath folds separators and case so `C:\Tools\App.EXE` matches
// `c:/tools/app.exe`. Wildcards are preserved.
func normalizePath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"`)
	p = strings.ReplaceAll(p, `\`, `/`)
	p = strings.ToLower(p)
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	return p
}

// matchPathPattern matches an executable path against a path pattern. A
// pattern that ends in a separator, or that names a folder, allows everything
// below it.
func matchPathPattern(procPath, pattern string) bool {
	p := normalizePath(procPath)
	pat := normalizePath(pattern)
	if p == "" || pat == "" {
		return false
	}
	if strings.HasSuffix(pat, "/") {
		return strings.HasPrefix(p, pat)
	}
	if p == pat || strings.HasPrefix(p, pat+"/") {
		return true
	}
	if ok, err := path.Match(pat, p); err == nil && ok {
		return true
	}
	return false
}

// matchAppPattern matches one policy entry against a process. Entries with a
// path separator are matched against the full executable path (a process whose
// path is unknown falls back to the entry's file name so a renamed copy in a
// different folder is still caught by name-only rules); bare names match the
// executable name in any folder, as before.
func matchAppPattern(proc ProcessInfo, pattern string) bool {
	raw := strings.TrimSpace(pattern)
	if raw == "" {
		return false
	}
	procName := normalizeAppName(proc.Name)
	patName := normalizeAppName(raw)
	if isPathPattern(raw) {
		if proc.Path != "" {
			return matchPathPattern(proc.Path, raw)
		}
		return matchName(procName, patName)
	}
	return matchName(procName, patName)
}

func matchName(procNorm, patNorm string) bool {
	if patNorm == "" {
		return false
	}
	if procNorm == patNorm {
		return true
	}
	if strings.TrimSuffix(procNorm, ".exe") == strings.TrimSuffix(patNorm, ".exe") {
		return true
	}
	if matched, err := filepath.Match(patNorm, procNorm); err == nil && matched {
		return true
	}
	return false
}

// signatureCacheEntry lets repeated enforcement passes (every 2s) reuse the
// Authenticode verdict; a replaced or modified file invalidates it. changeTime
// is the NTFS change time on Windows, which SetFileTime cannot restore.
type signatureCacheEntry struct {
	size       int64
	mtime      time.Time
	changeTime int64
	valid      bool
}

// isBlocked adds the optional Authenticode requirement on top of pattern
// matching: in whitelist mode with rule.VerifySignatures set, a process that
// matches an allowed entry must also carry a signature Windows trusts, so a
// student who overwrites (or drops a same-named copy at) the allowed location
// does not get a running application out of it.
func (p *PolicyEnforcer) isBlocked(proc ProcessInfo, rule core.PolicyRule) bool {
	if rule.Mode != PolicyModeWhitelist || !rule.VerifySignatures || len(rule.AllowedApps) == 0 {
		return processBlocked(proc, rule)
	}
	if !processAllowedByPattern(proc, rule) {
		return true
	}
	return !p.signatureTrusted(proc.Path)
}

func (p *PolicyEnforcer) signatureTrusted(path string) bool {
	if strings.TrimSpace(path) == "" {
		// Without a path there is nothing to verify; refuse rather than let an
		// unidentifiable process through a signed whitelist.
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	changeTime := fileChangeTime(path)
	p.sigMu.Lock()
	cached, ok := p.sigCache[path]
	p.sigMu.Unlock()
	if ok && cached.size == info.Size() && cached.mtime.Equal(info.ModTime()) && cached.changeTime == changeTime {
		return cached.valid
	}
	sig, verifyErr := p.verifySig(path)
	valid := false
	switch {
	case errors.Is(verifyErr, ErrSignatureUnsupported):
		// Platform without Authenticode (Linux/macOS): path matching stands.
		valid = true
	case verifyErr != nil:
		valid = false
	default:
		valid = sig.Valid
	}
	p.sigMu.Lock()
	p.sigCache[path] = signatureCacheEntry{size: info.Size(), mtime: info.ModTime(), changeTime: changeTime, valid: valid}
	p.sigMu.Unlock()
	return valid
}

func normalizeDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	if d == "" {
		return ""
	}
	if strings.Contains(d, "://") {
		if idx := strings.Index(d, "://"); idx >= 0 {
			d = d[idx+3:]
		}
	}
	if idx := strings.IndexByte(d, '/'); idx >= 0 {
		d = d[:idx]
	}
	if host, _, err := net.SplitHostPort(d); err == nil {
		d = host
	}
	d = strings.Trim(d, "[]")
	d = strings.TrimSuffix(d, ".")
	return d
}

func matchDomainPattern(hostNorm, pattern string) bool {
	pat := normalizeDomain(pattern)
	if pat == "" {
		return false
	}
	if strings.HasPrefix(pat, "*.") {
		base := strings.TrimPrefix(pat, "*.")
		return hostNorm == base || strings.HasSuffix(hostNorm, "."+base)
	}
	return hostNorm == pat || strings.HasSuffix(hostNorm, "."+pat)
}

func extractTargetHost(r *http.Request) string {
	if r.URL != nil && r.URL.Host != "" {
		return r.URL.Host
	}
	return r.Host
}

func removeHopByHopHeaders(h http.Header) {
	for _, k := range []string{
		"Connection",
		"Proxy-Connection",
		"Keep-Alive",
		"Proxy-Authenticate",
		"Proxy-Authorization",
		"Te",
		"Trailers",
		"Transfer-Encoding",
		"Upgrade",
	} {
		h.Del(k)
	}
}

func normalizeRule(rule core.PolicyRule) core.PolicyRule {
	out := cloneRule(rule)
	out.Mode = strings.ToLower(strings.TrimSpace(out.Mode))
	if out.Mode == "" {
		out.Mode = PolicyModeBlacklist
	}
	return out
}

func cloneRule(rule core.PolicyRule) core.PolicyRule {
	out := rule
	if rule.BlockedApps != nil {
		out.BlockedApps = append([]string(nil), rule.BlockedApps...)
	}
	if rule.AllowedApps != nil {
		out.AllowedApps = append([]string(nil), rule.AllowedApps...)
	}
	if rule.BlockedDomains != nil {
		out.BlockedDomains = append([]string(nil), rule.BlockedDomains...)
	}
	if rule.AllowedDomains != nil {
		out.AllowedDomains = append([]string(nil), rule.AllowedDomains...)
	}
	return out
}
