//go:build ts3integration

package main

import (
	"fmt"
	"os"
	"strconv"
	"sync"

	ts3plugin "github.com/icedream/go-ts3plugin"
	"github.com/icedream/go-ts3plugin/teamlog"
	"github.com/icedream/go-ts3plugin/teamspeak"
)

const integrationCommandKeyword = "ts3gotest"

type integrationConfig struct {
	runID          string
	serverAddress  string
	serverPassword string
	nickname       string
	identity       string
}

var integrationInitOnce sync.Once
var integrationInitResult bool

var integrationState = struct {
	sync.Mutex
	runID          string
	config         integrationConfig
	handlerID      uint64
	connectStarted bool
	shutdown       bool
}{}

func init() {
	ts3plugin.CommandKeyword = integrationCommandKeyword
	ts3plugin.Init = integrationInit
	ts3plugin.Shutdown = integrationShutdown
	ts3plugin.ProcessCommand = integrationProcessCommand
}

func integrationRequired(name string) (string, error) {
	value, ok := os.LookupEnv(name)
	if !ok {
		return "", fmt.Errorf("missing %s", name)
	}
	return value, nil
}

func integrationRequiredNonempty(name string) (string, error) {
	value, err := integrationRequired(name)
	if err != nil {
		return "", err
	}
	if value == "" {
		return "", fmt.Errorf("empty %s", name)
	}
	return value, nil
}

func loadIntegrationConfig() (integrationConfig, error) {
	var config integrationConfig
	var err error

	if config.runID, err = integrationRequiredNonempty("TS3_TEST_RUN_ID"); err != nil {
		return config, err
	}
	serverHost, err := integrationRequiredNonempty("TS3_TEST_SERVER_HOST")
	if err != nil {
		return config, err
	}
	if serverHost != "127.0.0.1" {
		return config, fmt.Errorf("TS3_TEST_SERVER_HOST must be 127.0.0.1")
	}

	portText, err := integrationRequired("TS3_TEST_SERVER_PORT")
	if err != nil {
		return config, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return config, fmt.Errorf("invalid TS3_TEST_SERVER_PORT %q", portText)
	}
	config.serverAddress = fmt.Sprintf("%s:%d", serverHost, port)

	if config.nickname, err = integrationRequiredNonempty("TS3_TEST_NICKNAME"); err != nil {
		return config, err
	}
	if config.identity, err = integrationRequired("TS3_TEST_IDENTITY"); err != nil {
		return config, err
	}
	if config.serverPassword, err = integrationRequired("TS3_TEST_SERVER_PASSWORD"); err != nil {
		return config, err
	}

	return config, nil
}

func integrationRunID() string {
	integrationState.Lock()
	defer integrationState.Unlock()
	return integrationState.runID
}

func integrationLogf(event string, severity teamlog.LogLevel) {
	functions := ts3plugin.Functions()
	if functions == nil {
		return
	}
	functions.LogMessage(fmt.Sprintf("TS3_TEST_%s run_id=%s", event, integrationRunID()), severity, Name, 0)
}

func integrationError(message string) bool {
	integrationLogf("ERROR "+message, teamlog.Error)
	return false
}

func integrationCleanupHandler(handlerID uint64) {
	functions := ts3plugin.Functions()
	if functions == nil || handlerID == 0 {
		return
	}
	if code := functions.StopConnection(handlerID, "TS3 integration test shutdown"); code != teamspeak.ErrorOK {
		integrationLogf(fmt.Sprintf("CLEANUP_ERROR op=stop code=%d", code), teamlog.Error)
	}
	if code := functions.DestroyServerConnectionHandler(handlerID); code != teamspeak.ErrorOK {
		integrationLogf(fmt.Sprintf("CLEANUP_ERROR op=destroy code=%d", code), teamlog.Error)
	}
}

func integrationInit() bool {
	integrationInitOnce.Do(func() {
		integrationInitResult = integrationInitImpl()
	})
	return integrationInitResult
}

func integrationInitImpl() bool {
	integrationState.Lock()
	integrationState.runID = os.Getenv("TS3_TEST_RUN_ID")
	integrationState.handlerID = 0
	integrationState.connectStarted = false
	integrationState.shutdown = false
	integrationState.Unlock()

	config, err := loadIntegrationConfig()
	if err != nil {
		return integrationError(err.Error())
	}

	functions := ts3plugin.Functions()
	if functions == nil {
		return integrationError("function pointers are unavailable")
	}

	originalTextHandler := ts3plugin.OnTextMessageEvent
	if originalTextHandler == nil {
		return integrationError("text-message handler is unavailable")
	}
	originalStatusHandler := ts3plugin.OnConnectedStatusChangeEvent

	ts3plugin.OnTextMessageEvent = func(
		serverConnectionHandlerID uint64,
		targetMode teamspeak.AnyID,
		toID teamspeak.AnyID,
		fromID teamspeak.AnyID,
		fromName string,
		fromUniqueIdentifier string,
		message string,
		ffIgnored bool,
	) int {
		integrationLogf(fmt.Sprintf("TEXT_ENTER handler=%d", serverConnectionHandlerID), teamlog.Info)
		result := originalTextHandler(
			serverConnectionHandlerID,
			targetMode,
			toID,
			fromID,
			fromName,
			fromUniqueIdentifier,
			message,
			ffIgnored,
		)
		integrationLogf(fmt.Sprintf("TEXT_EXIT handler=%d", serverConnectionHandlerID), teamlog.Info)
		return result
	}

	ts3plugin.OnConnectedStatusChangeEvent = func(serverConnectionHandlerID uint64, newStatus int, errorNumber uint) {
		integrationLogf(fmt.Sprintf("STATUS handler=%d status=%d error=%d", serverConnectionHandlerID, newStatus, errorNumber), teamlog.Info)
		if originalStatusHandler != nil {
			originalStatusHandler(serverConnectionHandlerID, newStatus, errorNumber)
		}
	}

	integrationState.Lock()
	integrationState.runID = config.runID
	integrationState.config = config
	integrationState.Unlock()

	integrationLogf("INIT_OK", teamlog.Info)
	return true
}

func integrationProcessCommand(serverConnectionHandlerID uint64, command string) bool {
	if command != "connect" {
		return false
	}

	integrationState.Lock()
	if integrationState.connectStarted || integrationState.shutdown {
		integrationState.Unlock()
		return true
	}
	integrationState.connectStarted = true
	config := integrationState.config
	integrationState.Unlock()

	if config.runID == "" {
		integrationState.Lock()
		integrationState.connectStarted = false
		integrationState.Unlock()
		integrationLogf("GUI_CONNECT_ERROR configuration is unavailable", teamlog.Error)
		return true
	}

	functions := ts3plugin.Functions()
	if functions == nil {
		integrationState.Lock()
		integrationState.connectStarted = false
		integrationState.Unlock()
		integrationLogf("GUI_CONNECT_ERROR function pointers are unavailable", teamlog.Error)
		return true
	}

	handlerID, code := functions.GuiConnect(
		ts3plugin.PLUGIN_CONNECT_TAB_NEW,
		config.runID,
		config.serverAddress,
		config.serverPassword,
		config.nickname,
		"",
		"",
		"",
		"",
		"",
		"",
		config.identity,
		"",
		"",
	)
	if code != teamspeak.ErrorOK {
		integrationState.Lock()
		integrationState.connectStarted = false
		integrationState.Unlock()
		integrationLogf(fmt.Sprintf("GUI_CONNECT_ERROR code=%d", code), teamlog.Error)
		return true
	}

	integrationState.Lock()
	shutdown := integrationState.shutdown
	if !shutdown {
		integrationState.handlerID = handlerID
	}
	integrationState.Unlock()
	if shutdown {
		integrationCleanupHandler(handlerID)
		return true
	}

	integrationLogf(fmt.Sprintf("GUI_CONNECT_OK handler=%d", handlerID), teamlog.Info)
	return true
}

func integrationShutdown() {
	integrationState.Lock()
	if integrationState.shutdown {
		integrationState.Unlock()
		return
	}
	integrationState.shutdown = true
	handlerID := integrationState.handlerID
	integrationState.handlerID = 0
	integrationState.Unlock()

	integrationCleanupHandler(handlerID)
	integrationLogf("SHUTDOWN", teamlog.Info)
}
