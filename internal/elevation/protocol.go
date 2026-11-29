package elevation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

const (
	SchemaVersion            = 1
	WindowsCancelledExitCode = 1223
	maxProtocolFileBytes     = 1 << 20
)

var ErrCancelled = errors.New("elevation request cancelled")

type Request struct {
	Operation     launchpad.Stage          `json:"operation,omitempty"`
	JournalPath   string                   `json:"journalPath,omitempty"`
	JournalDigest string                   `json:"journalDigest,omitempty"`
	SchemaVersion int                      `json:"schemaVersion"`
	Profile       launchpad.Profile        `json:"profile"`
	Options       launchpad.ApplyOptions   `json:"options"`
	ResponsePath  string                   `json:"responsePath"`
	EventsPath    string                   `json:"eventsPath,omitempty"`
	Language      string                   `json:"language,omitempty"`
	WindowsTarget *launchpad.WindowsTarget `json:"windowsTarget,omitempty"`
	SessionID     string                   `json:"sessionId,omitempty"`
	Revoke        *launchpad.RevokeOptions `json:"revoke,omitempty"`
}

type Response struct {
	Report launchpad.Report `json:"report"`
	Error  string           `json:"error,omitempty"`
}

func NewRequest(profile launchpad.Profile, options launchpad.ApplyOptions, responsePath, eventsPath, language string) Request {
	return Request{
		SchemaVersion: SchemaVersion,
		Operation:     launchpad.StageApply,
		Profile:       profile,
		Options:       options,
		ResponsePath:  responsePath,
		EventsPath:    eventsPath,
		Language:      language,
	}
}

// NewPlanRequest is a read-only elevation step. It cannot carry Apply consent.
func NewPlanRequest(profile launchpad.Profile, sessionID, responsePath, eventsPath, language string) Request {
	request := NewRequest(profile, launchpad.ApplyOptions{SessionID: sessionID}, responsePath, eventsPath, language)
	request.Operation = launchpad.StagePlan
	return request
}

// Review runs only the read-only operation. Callers attach the original
// Windows target to ctx before entering the elevated review or Apply.
func Review(ctx context.Context, engine *launchpad.Engine, request Request) (launchpad.Report, error) {
	if request.Options.SessionID != "" {
		return engine.PlanSession(ctx, request.Profile, request.Options.SessionID)
	}
	return engine.Plan(ctx, request.Profile)
}

func NewRollbackRequest(journalPath, journalDigest, responsePath, eventsPath string) Request {
	return Request{SchemaVersion: SchemaVersion, Operation: launchpad.StageRollback,
		JournalPath: journalPath, JournalDigest: journalDigest, ResponsePath: responsePath, EventsPath: eventsPath,
		Options: launchpad.ApplyOptions{Confirmed: true}}
}

func NewRevokeRequest(sessionID string, options launchpad.RevokeOptions, responsePath, eventsPath string) Request {
	return Request{SchemaVersion: SchemaVersion, Operation: launchpad.StageRevoke,
		SessionID: sessionID, Revoke: &options, ResponsePath: responsePath, EventsPath: eventsPath,
		Options: launchpad.ApplyOptions{Confirmed: options.Confirmed}}
}

func PrecreateFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("elevation protocol path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

func WriteRequest(path string, request Request) (string, error) {
	if err := validateRequest(request); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(request, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return "", err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return Digest(data), nil
}

func VerifyRequest(path, expectedDigest string) (Request, error) {
	data, err := readBoundedRegularFile(path)
	if err != nil {
		return Request{}, err
	}
	if !strings.EqualFold(Digest(data), strings.TrimSpace(expectedDigest)) {
		return Request{}, errors.New("elevated request integrity check failed")
	}
	var request Request
	if err := json.Unmarshal(data, &request); err != nil {
		return Request{}, err
	}
	if err := validateRequest(request); err != nil {
		return Request{}, err
	}
	if err := validateProtocolPaths(path, request); err != nil {
		return Request{}, err
	}
	return request, nil
}

// ConsumeRequest verifies an immutable elevation request and removes the
// request file before returning its in-memory contents. Profiles may contain
// short-lived credentials, so a helper must not leave the serialized request
// on disk for the duration of Apply.
func ConsumeRequest(path, expectedDigest string) (Request, error) {
	request, err := VerifyRequest(path, expectedDigest)
	if err != nil {
		return Request{}, err
	}
	if err := os.Remove(path); err != nil {
		return Request{}, fmt.Errorf("remove verified elevation request: %w", err)
	}
	return request, nil
}

func validateRequest(request Request) error {
	if request.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported elevation request schema %d", request.SchemaVersion)
	}
	if strings.TrimSpace(request.ResponsePath) == "" {
		return errors.New("elevation response path is required")
	}
	if request.Operation == launchpad.StagePlan {
		if request.Options != (launchpad.ApplyOptions{SessionID: request.Options.SessionID}) ||
			(request.Options.SessionID != "" && !launchpad.ValidSessionID(request.Options.SessionID)) {
			return errors.New("elevated Plan accepts only read-only review options")
		}
		if request.WindowsTarget != nil {
			if err := request.WindowsTarget.Validate(); err != nil {
				return err
			}
		}
		return request.Profile.Validate()
	}
	if !request.Options.Confirmed {
		return errors.New("elevated helper accepts only explicitly confirmed mutation requests")
	}
	if request.Operation == launchpad.StageRollback {
		if !filepath.IsAbs(request.JournalPath) {
			return errors.New("rollback journal path must be absolute")
		}
		if decoded, err := hex.DecodeString(request.JournalDigest); err != nil || len(decoded) != sha256.Size {
			return errors.New("rollback requires the reviewed journal digest")
		}
		return nil
	}
	if request.Operation == launchpad.StageRevoke {
		if request.Revoke == nil || !request.Revoke.Confirmed || !launchpad.ValidSessionID(request.SessionID) {
			return errors.New("revoke requires an explicitly confirmed session ID")
		}
		return nil
	}
	if request.Operation != "" && request.Operation != launchpad.StageApply && request.Operation != launchpad.StageJoin {
		return errors.New("unsupported elevation operation")
	}
	if request.Operation == launchpad.StageJoin && !launchpad.ValidSessionID(request.Options.SessionID) {
		return errors.New("join elevation requires a valid session ID")
	}
	if request.WindowsTarget != nil {
		if err := request.WindowsTarget.Validate(); err != nil {
			return err
		}
	}
	planDigest := strings.TrimSpace(request.Options.ExpectedPlanDigest)
	if decoded, err := hex.DecodeString(planDigest); err != nil || len(decoded) != sha256.Size {
		return errors.New("elevated helper requires the digest of the explicitly reviewed plan")
	}
	if strings.TrimSpace(request.ResponsePath) == "" {
		return errors.New("elevation response path is required")
	}
	if err := request.Profile.Validate(); err != nil {
		return err
	}
	return nil
}

func validateProtocolPaths(requestPath string, request Request) error {
	directory := filepath.Clean(filepath.Dir(requestPath))
	if filepath.Clean(filepath.Dir(request.ResponsePath)) != directory ||
		filepath.Base(request.ResponsePath) != "response.json" {
		return errors.New("elevation response path must be the precreated response.json beside the request")
	}
	if request.EventsPath != "" &&
		(filepath.Clean(filepath.Dir(request.EventsPath)) != directory ||
			filepath.Base(request.EventsPath) != "events.jsonl") {
		return errors.New("elevation event path must be the precreated events.jsonl beside the request")
	}
	return nil
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func WriteResponse(path string, response Response) error {
	data, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		return err
	}
	file, err := openExistingWriteFile(path, false)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func ReadResponse(path string) (Response, error) {
	data, err := readBoundedRegularFile(path)
	if err != nil {
		return Response{}, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return Response{}, errors.New("elevated helper returned an empty response")
	}
	var response Response
	if err := json.Unmarshal(data, &response); err != nil {
		return Response{}, err
	}
	return response, nil
}

func OpenEventFile(path string) (*os.File, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("elevation event path is required")
	}
	return openExistingWriteFile(path, true)
}

func readBoundedRegularFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("elevation protocol path must be a regular file")
	}
	if info.Size() > maxProtocolFileBytes {
		return nil, errors.New("elevation protocol file exceeds the size limit")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, maxProtocolFileBytes+1))
}

func ParseArguments(args []string) (requestPath, digest string, err error) {
	values := map[string]string{}
	for index := 0; index < len(args); index++ {
		if !strings.HasPrefix(args[index], "--") || index+1 >= len(args) {
			return "", "", errors.New("invalid elevated helper arguments")
		}
		values[strings.TrimPrefix(args[index], "--")] = args[index+1]
		index++
	}
	requestPath = strings.TrimSpace(values["request"])
	digest = strings.TrimSpace(values["sha256"])
	if requestPath == "" || digest == "" {
		return "", "", errors.New("elevated helper requires --request and --sha256")
	}
	return requestPath, digest, nil
}

func WindowsStartProcessScript(executable string, arguments []string) string {
	quoted := make([]string, len(arguments))
	for index, argument := range arguments {
		quoted[index] = QuoteWindowsArgument(argument)
	}
	argumentLine := strings.Join(quoted, " ")
	return fmt.Sprintf(
		"$ErrorActionPreference='Stop'; try {"+
			"$p=Start-Process -FilePath %s -ArgumentList %s -Verb RunAs -Wait -PassThru; exit $p.ExitCode "+
			"} catch { $e=$_.Exception; while ($null -ne $e) { "+
			"if (($e -is [System.ComponentModel.Win32Exception]) -and ($e.NativeErrorCode -eq %d)) { exit %d }; "+
			"$e=$e.InnerException }; [Console]::Error.WriteLine($_.Exception.Message); exit 1 }",
		powerShellSingleQuote(executable),
		powerShellSingleQuote(argumentLine),
		WindowsCancelledExitCode,
		WindowsCancelledExitCode,
	)
}

func QuoteWindowsArgument(value string) string {
	if value == "" {
		return `""`
	}
	if !strings.ContainsAny(value, " \t\n\v\"") {
		return value
	}
	var quoted strings.Builder
	quoted.WriteByte('"')
	backslashes := 0
	for _, character := range value {
		if character == '\\' {
			backslashes++
			continue
		}
		if character == '"' {
			quoted.WriteString(strings.Repeat(`\`, backslashes*2+1))
			quoted.WriteRune(character)
			backslashes = 0
			continue
		}
		quoted.WriteString(strings.Repeat(`\`, backslashes))
		backslashes = 0
		quoted.WriteRune(character)
	}
	quoted.WriteString(strings.Repeat(`\`, backslashes*2))
	quoted.WriteByte('"')
	return quoted.String()
}

func powerShellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func UTF16LEBase64(value string) string {
	var encoded bytes.Buffer
	for _, unit := range utf16.Encode([]rune(value)) {
		_ = binary.Write(&encoded, binary.LittleEndian, unit)
	}
	return base64.StdEncoding.EncodeToString(encoded.Bytes())
}
