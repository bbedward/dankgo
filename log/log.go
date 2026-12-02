package log

import (
	"io"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	cblog "github.com/charmbracelet/log"
	"github.com/mattn/go-isatty"
	"github.com/muesli/termenv"
)

type Logger struct{ *cblog.Logger }

func (l *Logger) Printf(format string, v ...any) { l.Infof(format, v...) }

func (l *Logger) Fatalf(format string, v ...any) { l.Logger.Fatalf(format, v...) }

var (
	logger     *Logger
	initLogger sync.Once

	logMu     sync.Mutex
	logFile   *os.File
	logStderr io.Writer = os.Stderr

	envPrefix     = "DANK"
	displayPrefix = " go"

	ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
)

type ansiStripWriter struct{ w io.Writer }

func (a *ansiStripWriter) Write(p []byte) (int, error) {
	stripped := ansiRe.ReplaceAll(p, nil)
	if _, err := a.w.Write(stripped); err != nil {
		return 0, err
	}
	return len(p), nil
}

func SetEnvPrefix(prefix string) {
	if prefix == "" {
		return
	}
	envPrefix = strings.ToUpper(prefix)
	if logger == nil {
		return
	}
	ApplyEnvOverrides()
}

func SetPrefix(p string) {
	displayPrefix = p
	if logger == nil {
		return
	}
	logger.Logger.SetPrefix(p)
}

func levelEnv() string { return os.Getenv(envPrefix + "_LOG_LEVEL") }
func fileEnv() string  { return os.Getenv(envPrefix + "_LOG_FILE") }

func parseLevel(level string) cblog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return cblog.DebugLevel
	case "info":
		return cblog.InfoLevel
	case "warn", "warning":
		return cblog.WarnLevel
	case "error":
		return cblog.ErrorLevel
	case "fatal":
		return cblog.FatalLevel
	default:
		return cblog.InfoLevel
	}
}

// GetQtLoggingRules returns a QT_LOGGING_RULES string that mirrors the
// configured <PREFIX>_LOG_LEVEL so Qt-side logs respect the same threshold.
func GetQtLoggingRules() string {
	level := levelEnv()
	if level == "" {
		level = "info"
	}

	// scene.warning carries QML engine errors, so only the error and fatal levels mute it.
	var rules []string
	switch strings.ToLower(level) {
	case "fatal":
		rules = []string{"*.debug=false", "*.info=false", "*.warning=false", "*.critical=false"}
	case "error":
		rules = []string{"*.debug=false", "*.info=false", "*.warning=false"}
	case "warn", "warning":
		rules = []string{"*.debug=false", "*.info=false"}
	case "debug":
		return ""
	default:
		rules = []string{"*.debug=false"}
	}

	return strings.Join(rules, ";")
}

func GetLogger() *Logger {
	initLogger.Do(func() {
		styles := cblog.DefaultStyles()
		styles.Levels[cblog.FatalLevel] = lipgloss.NewStyle().
			SetString(" FATAL").
			Foreground(lipgloss.Color("1"))
		styles.Levels[cblog.ErrorLevel] = lipgloss.NewStyle().
			SetString(" ERROR").
			Foreground(lipgloss.Color("9"))
		styles.Levels[cblog.WarnLevel] = lipgloss.NewStyle().
			SetString("  WARN").
			Foreground(lipgloss.Color("3"))
		styles.Levels[cblog.InfoLevel] = lipgloss.NewStyle().
			SetString("  INFO").
			Foreground(lipgloss.Color("2"))
		styles.Levels[cblog.DebugLevel] = lipgloss.NewStyle().
			SetString(" DEBUG").
			Foreground(lipgloss.Color("4"))

		base := cblog.New(logStderr)
		base.SetStyles(styles)
		base.SetReportTimestamp(false)

		level := cblog.InfoLevel
		if envLevel := levelEnv(); envLevel != "" {
			level = parseLevel(envLevel)
		}
		base.SetLevel(level)
		base.SetPrefix(displayPrefix)

		logger = &Logger{base}

		if path := fileEnv(); path != "" {
			logMu.Lock()
			_ = attachLogFile(logger, path)
			logMu.Unlock()
		}
	})
	return logger
}

func SetLevel(level string) {
	GetLogger().SetLevel(parseLevel(level))
}

// SetLogFile also appends to path, without colors; "" detaches the file. O_APPEND keeps Go and QML lines whole.
func SetLogFile(path string) error {
	l := GetLogger()

	logMu.Lock()
	defer logMu.Unlock()

	return attachLogFile(l, path)
}

// attachLogFile must not call GetLogger: it runs inside the GetLogger once-init,
// and re-entering the once deadlocks on its own mutex.
func attachLogFile(l *Logger, path string) error {
	if logFile != nil {
		logFile.Close()
		logFile = nil
	}

	if path == "" {
		l.SetOutput(logStderr)
		applyColorProfile(l, logStderr)
		return nil
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	logFile = f
	out := io.MultiWriter(logStderr, &ansiStripWriter{w: f})
	l.SetOutput(out)
	applyColorProfile(l, logStderr)
	return nil
}

func applyColorProfile(l *Logger, stderr io.Writer) {
	f, ok := stderr.(*os.File)
	if !ok {
		l.SetColorProfile(termenv.Ascii)
		return
	}
	if isatty.IsTerminal(f.Fd()) {
		l.SetColorProfile(termenv.ANSI)
		return
	}
	l.SetColorProfile(termenv.Ascii)
}

// ApplyEnvOverrides re-reads <PREFIX>_LOG_LEVEL and <PREFIX>_LOG_FILE, for after CLI flags rewrote them.
func ApplyEnvOverrides() {
	GetLogger()
	if level := levelEnv(); level != "" {
		SetLevel(level)
	}
	if path := fileEnv(); path != "" {
		if err := SetLogFile(path); err != nil {
			Warnf("Failed to open log file %q: %v", path, err)
		}
	}
}

func Debug(msg any, kv ...any)       { GetLogger().Logger.Debug(msg, kv...) }
func Debugf(format string, v ...any) { GetLogger().Logger.Debugf(format, v...) }
func Info(msg any, kv ...any)        { GetLogger().Logger.Info(msg, kv...) }
func Infof(format string, v ...any)  { GetLogger().Logger.Infof(format, v...) }
func Warn(msg any, kv ...any)        { GetLogger().Logger.Warn(msg, kv...) }
func Warnf(format string, v ...any)  { GetLogger().Logger.Warnf(format, v...) }
func Error(msg any, kv ...any)       { GetLogger().Logger.Error(msg, kv...) }
func Errorf(format string, v ...any) { GetLogger().Logger.Errorf(format, v...) }
func Fatal(msg any, kv ...any)       { GetLogger().Logger.Fatal(msg, kv...) }
func Fatalf(format string, v ...any) { GetLogger().Logger.Fatalf(format, v...) }
