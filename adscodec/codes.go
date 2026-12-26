// SPDX-License-Identifier: MIT

package adscodec

import "fmt"

// ADS command IDs, in the Command field of the AMS header.
const (
	CmdReadDeviceInfo     uint16 = 1
	CmdRead               uint16 = 2
	CmdWrite              uint16 = 3
	CmdReadState          uint16 = 4
	CmdWriteControl       uint16 = 5
	CmdAddNotification    uint16 = 6
	CmdDeleteNotification uint16 = 7
	CmdNotification       uint16 = 8
	CmdReadWrite          uint16 = 9
)

// State flags of the AMS header.
const (
	FlagResponse uint16 = 0x0001
	FlagCommand  uint16 = 0x0004
)

// Index groups of the symbol services.
const (
	GroupHandleByName  uint32 = 0xF003 // ReadWrite: name to handle
	GroupValueByName   uint32 = 0xF004 // ReadWrite: name to value
	GroupValueByHandle uint32 = 0xF005 // Read, Write, notifications: the offset is the handle
	GroupReleaseHandle uint32 = 0xF006 // Write: the data is the handle
	GroupInfoByName    uint32 = 0xF007 // ReadWrite: name to index group, offset and size
	GroupSymbolVersion uint32 = 0xF008 // Read: a byte that changes with the symbol table, but not with an online change
	GroupInfoByNameEx  uint32 = 0xF009 // ReadWrite: name to [Symbol]
	GroupSymbolUpload  uint32 = 0xF00B // Read: every [Symbol]
	GroupUploadInfo    uint32 = 0xF00C // Read: the first 8 bytes of [UploadInfo]
	GroupTypeUpload    uint32 = 0xF00E // Read: every [DataType]
	GroupUploadInfo2   uint32 = 0xF00F // Read: [UploadInfo]
	GroupTypeByName    uint32 = 0xF011 // ReadWrite: name to [DataType]
)

// State is the ADS state of a device.
type State uint16

// ADS states.
const (
	StateInvalid      State = 0
	StateIdle         State = 1
	StateReset        State = 2
	StateInit         State = 3
	StateStart        State = 4
	StateRun          State = 5
	StateStop         State = 6
	StateSaveConfig   State = 7
	StateLoadConfig   State = 8
	StatePowerFailure State = 9
	StatePowerGood    State = 10
	StateError        State = 11
	StateShutdown     State = 12
	StateSuspend      State = 13
	StateResume       State = 14
	StateConfig       State = 15
	StateReconfig     State = 16
	StateStopping     State = 17
	StateIncompatible State = 18
	StateException    State = 19
)

var stateNames = [...]string{
	"Invalid", "Idle", "Reset", "Init", "Start", "Run", "Stop", "SaveConfig", "LoadConfig", "PowerFailure",
	"PowerGood", "Error", "Shutdown", "Suspend", "Resume", "Config", "Reconfig", "Stopping", "Incompatible", "Exception",
}

// String returns the name of the state, such as "Run".
func (s State) String() string {
	if int(s) < len(stateNames) {
		return stateNames[s]
	}
	return fmt.Sprintf("State(%d)", uint16(s))
}

// TransMode says when a device sends a notification.
type TransMode uint32

// Transmission modes.
const (
	TransCyclic   TransMode = 3 // every cycle
	TransOnChange TransMode = 4 // when the value differs at the end of a cycle
	// The same, looked at in the context of the task that the value belongs to.
	TransCyclicInContext   TransMode = 5
	TransOnChangeInContext TransMode = 6
)

// ReturnCode is an ADS or AMS return code. Every value but 0 is an error, and
// errors.Is finds one in a chain: errors.Is(err, adscodec.CodeSymbolNotFound).
type ReturnCode uint32

// Return codes this module uses or tests for. A device may send others.
const (
	CodeOK                     ReturnCode = 0
	CodeTargetPortNotFound     ReturnCode = 0x006
	CodeTargetMachineNotFound  ReturnCode = 0x007
	CodeDeviceError            ReturnCode = 0x700
	CodeServiceNotSupported    ReturnCode = 0x701
	CodeInvalidIndexGroup      ReturnCode = 0x702
	CodeInvalidIndexOffset     ReturnCode = 0x703
	CodeInvalidAccess          ReturnCode = 0x704
	CodeInvalidSize            ReturnCode = 0x705
	CodeInvalidData            ReturnCode = 0x706
	CodeNotReady               ReturnCode = 0x707
	CodeBusy                   ReturnCode = 0x708
	CodeNoMemory               ReturnCode = 0x70A
	CodeInvalidParameter       ReturnCode = 0x70B
	CodeNotFound               ReturnCode = 0x70C
	CodeSymbolNotFound         ReturnCode = 0x710
	CodeSymbolVersionInvalid   ReturnCode = 0x711
	CodeInvalidState           ReturnCode = 0x712
	CodeTransModeNotSupported  ReturnCode = 0x713
	CodeInvalidNotifyHandle    ReturnCode = 0x714
	CodeNoMoreHandles          ReturnCode = 0x716
	CodeDeviceTimeout          ReturnCode = 0x719
	CodeAccessDenied           ReturnCode = 0x723
	CodeClientTimeoutElapsed   ReturnCode = 0x745
	CodeInvalidResponseContent ReturnCode = 0x754
)

var codeTexts = map[ReturnCode]string{
	CodeOK:                     "no error",
	CodeTargetPortNotFound:     "target port not found",
	CodeTargetMachineNotFound:  "target machine not found",
	CodeDeviceError:            "device error",
	CodeServiceNotSupported:    "service is not supported",
	CodeInvalidIndexGroup:      "invalid index group",
	CodeInvalidIndexOffset:     "invalid index offset",
	CodeInvalidAccess:          "reading or writing not permitted",
	CodeInvalidSize:            "parameter size not correct",
	CodeInvalidData:            "invalid parameter value",
	CodeNotReady:               "device is not ready",
	CodeBusy:                   "device is busy",
	CodeNoMemory:               "out of memory",
	CodeInvalidParameter:       "invalid parameter",
	CodeNotFound:               "not found",
	CodeSymbolNotFound:         "symbol not found",
	CodeSymbolVersionInvalid:   "symbol version invalid",
	CodeInvalidState:           "device is in an invalid state",
	CodeTransModeNotSupported:  "transmission mode not supported",
	CodeInvalidNotifyHandle:    "notification handle is invalid",
	CodeNoMoreHandles:          "no more handles",
	CodeDeviceTimeout:          "device has a timeout",
	CodeAccessDenied:           "access denied",
	CodeClientTimeoutElapsed:   "timeout elapsed",
	CodeInvalidResponseContent: "invalid response received",
}

// Error describes the code, such as "ads: symbol not found (0x710)".
func (c ReturnCode) Error() string {
	if t, ok := codeTexts[c]; ok {
		return fmt.Sprintf("ads: %s (0x%X)", t, uint32(c))
	}
	return fmt.Sprintf("ads: error 0x%X", uint32(c))
}

// Err returns nil for [CodeOK], and the code as an error otherwise.
func (c ReturnCode) Err() error {
	if c == CodeOK {
		return nil
	}
	return c
}
