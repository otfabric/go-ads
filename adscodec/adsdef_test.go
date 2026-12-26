// SPDX-License-Identifier: MIT

package adscodec_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
)

const adsDef = "testdata/beckhoff/AdsDef.h"

// headerNames has the name in AdsDef.h of each constant that is in it.
var headerNames = map[string]struct {
	value  any
	header string
}{
	"CmdReadDeviceInfo":     {adscodec.CmdReadDeviceInfo, "ADSSRVID_READDEVICEINFO"},
	"CmdRead":               {adscodec.CmdRead, "ADSSRVID_READ"},
	"CmdWrite":              {adscodec.CmdWrite, "ADSSRVID_WRITE"},
	"CmdReadState":          {adscodec.CmdReadState, "ADSSRVID_READSTATE"},
	"CmdWriteControl":       {adscodec.CmdWriteControl, "ADSSRVID_WRITECTRL"},
	"CmdAddNotification":    {adscodec.CmdAddNotification, "ADSSRVID_ADDDEVICENOTE"},
	"CmdDeleteNotification": {adscodec.CmdDeleteNotification, "ADSSRVID_DELDEVICENOTE"},
	"CmdNotification":       {adscodec.CmdNotification, "ADSSRVID_DEVICENOTE"},
	"CmdReadWrite":          {adscodec.CmdReadWrite, "ADSSRVID_READWRITE"},

	"GroupHandleByName":  {adscodec.GroupHandleByName, "ADSIGRP_SYM_HNDBYNAME"},
	"GroupValueByName":   {adscodec.GroupValueByName, "ADSIGRP_SYM_VALBYNAME"},
	"GroupValueByHandle": {adscodec.GroupValueByHandle, "ADSIGRP_SYM_VALBYHND"},
	"GroupReleaseHandle": {adscodec.GroupReleaseHandle, "ADSIGRP_SYM_RELEASEHND"},
	"GroupInfoByName":    {adscodec.GroupInfoByName, "ADSIGRP_SYM_INFOBYNAME"},
	"GroupSymbolVersion": {adscodec.GroupSymbolVersion, "ADSIGRP_SYM_VERSION"},
	"GroupInfoByNameEx":  {adscodec.GroupInfoByNameEx, "ADSIGRP_SYM_INFOBYNAMEEX"},
	"GroupSymbolUpload":  {adscodec.GroupSymbolUpload, "ADSIGRP_SYM_UPLOAD"},
	"GroupUploadInfo":    {adscodec.GroupUploadInfo, "ADSIGRP_SYM_UPLOADINFO"},
	"GroupTypeUpload":    {adscodec.GroupTypeUpload, "ADSIGRP_SYM_DT_UPLOAD"},
	"GroupUploadInfo2":   {adscodec.GroupUploadInfo2, "ADSIGRP_SYM_UPLOADINFO2"},
	"GroupSumRead":       {adscodec.GroupSumRead, "ADSIGRP_SUMUP_READ"},
	"GroupSumWrite":      {adscodec.GroupSumWrite, "ADSIGRP_SUMUP_WRITE"},
	"GroupSumReadWrite":  {adscodec.GroupSumReadWrite, "ADSIGRP_SUMUP_READWRITE"},
	"GroupSumReadEx":     {adscodec.GroupSumReadEx, "ADSIGRP_SUMUP_READEX"},
	"GroupSumReadEx2":    {adscodec.GroupSumReadEx2, "ADSIGRP_SUMUP_READEX2"},

	"StateInvalid":      {adscodec.StateInvalid, "ADSSTATE_INVALID"},
	"StateIdle":         {adscodec.StateIdle, "ADSSTATE_IDLE"},
	"StateReset":        {adscodec.StateReset, "ADSSTATE_RESET"},
	"StateInit":         {adscodec.StateInit, "ADSSTATE_INIT"},
	"StateStart":        {adscodec.StateStart, "ADSSTATE_START"},
	"StateRun":          {adscodec.StateRun, "ADSSTATE_RUN"},
	"StateStop":         {adscodec.StateStop, "ADSSTATE_STOP"},
	"StateSaveConfig":   {adscodec.StateSaveConfig, "ADSSTATE_SAVECFG"},
	"StateLoadConfig":   {adscodec.StateLoadConfig, "ADSSTATE_LOADCFG"},
	"StatePowerFailure": {adscodec.StatePowerFailure, "ADSSTATE_POWERFAILURE"},
	"StatePowerGood":    {adscodec.StatePowerGood, "ADSSTATE_POWERGOOD"},
	"StateError":        {adscodec.StateError, "ADSSTATE_ERROR"},
	"StateShutdown":     {adscodec.StateShutdown, "ADSSTATE_SHUTDOWN"},
	"StateSuspend":      {adscodec.StateSuspend, "ADSSTATE_SUSPEND"},
	"StateResume":       {adscodec.StateResume, "ADSSTATE_RESUME"},
	"StateConfig":       {adscodec.StateConfig, "ADSSTATE_CONFIG"},
	"StateReconfig":     {adscodec.StateReconfig, "ADSSTATE_RECONFIG"},
	"StateStopping":     {adscodec.StateStopping, "ADSSTATE_STOPPING"},
	"StateIncompatible": {adscodec.StateIncompatible, "ADSSTATE_INCOMPATIBLE"},
	"StateException":    {adscodec.StateException, "ADSSTATE_EXCEPTION"},

	"TransCyclic":            {adscodec.TransCyclic, "ADSTRANS_SERVERCYCLE"},
	"TransOnChange":          {adscodec.TransOnChange, "ADSTRANS_SERVERONCHA"},
	"TransCyclicInContext":   {adscodec.TransCyclicInContext, "ADSTRANS_SERVERCYCLE2"},
	"TransOnChangeInContext": {adscodec.TransOnChangeInContext, "ADSTRANS_SERVERONCHA2"},

	"CodeOK":                     {adscodec.CodeOK, "ADSERR_NOERR"},
	"CodeTargetPortNotFound":     {adscodec.CodeTargetPortNotFound, "GLOBALERR_TARGET_PORT"},
	"CodeTargetMachineNotFound":  {adscodec.CodeTargetMachineNotFound, "GLOBALERR_MISSING_ROUTE"},
	"CodeDeviceError":            {adscodec.CodeDeviceError, "ADSERR_DEVICE_ERROR"},
	"CodeServiceNotSupported":    {adscodec.CodeServiceNotSupported, "ADSERR_DEVICE_SRVNOTSUPP"},
	"CodeInvalidIndexGroup":      {adscodec.CodeInvalidIndexGroup, "ADSERR_DEVICE_INVALIDGRP"},
	"CodeInvalidIndexOffset":     {adscodec.CodeInvalidIndexOffset, "ADSERR_DEVICE_INVALIDOFFSET"},
	"CodeInvalidAccess":          {adscodec.CodeInvalidAccess, "ADSERR_DEVICE_INVALIDACCESS"},
	"CodeInvalidSize":            {adscodec.CodeInvalidSize, "ADSERR_DEVICE_INVALIDSIZE"},
	"CodeInvalidData":            {adscodec.CodeInvalidData, "ADSERR_DEVICE_INVALIDDATA"},
	"CodeNotReady":               {adscodec.CodeNotReady, "ADSERR_DEVICE_NOTREADY"},
	"CodeBusy":                   {adscodec.CodeBusy, "ADSERR_DEVICE_BUSY"},
	"CodeNoMemory":               {adscodec.CodeNoMemory, "ADSERR_DEVICE_NOMEMORY"},
	"CodeInvalidParameter":       {adscodec.CodeInvalidParameter, "ADSERR_DEVICE_INVALIDPARM"},
	"CodeNotFound":               {adscodec.CodeNotFound, "ADSERR_DEVICE_NOTFOUND"},
	"CodeSymbolNotFound":         {adscodec.CodeSymbolNotFound, "ADSERR_DEVICE_SYMBOLNOTFOUND"},
	"CodeSymbolVersionInvalid":   {adscodec.CodeSymbolVersionInvalid, "ADSERR_DEVICE_SYMBOLVERSIONINVALID"},
	"CodeInvalidState":           {adscodec.CodeInvalidState, "ADSERR_DEVICE_INVALIDSTATE"},
	"CodeTransModeNotSupported":  {adscodec.CodeTransModeNotSupported, "ADSERR_DEVICE_TRANSMODENOTSUPP"},
	"CodeInvalidNotifyHandle":    {adscodec.CodeInvalidNotifyHandle, "ADSERR_DEVICE_NOTIFYHNDINVALID"},
	"CodeNoMoreHandles":          {adscodec.CodeNoMoreHandles, "ADSERR_DEVICE_NOMOREHDLS"},
	"CodeDeviceTimeout":          {adscodec.CodeDeviceTimeout, "ADSERR_DEVICE_TIMEOUT"},
	"CodeAccessDenied":           {adscodec.CodeAccessDenied, "ADSERR_DEVICE_ACCESSDENIED"},
	"CodeClientTimeoutElapsed":   {adscodec.CodeClientTimeoutElapsed, "ADSERR_CLIENT_SYNCTIMEOUT"},
	"CodeInvalidResponseContent": {adscodec.CodeInvalidResponseContent, "ADSERR_CLIENT_SYNCRESINVALID"},

	"SymbolFlagPersistent":       {adscodec.SymbolFlagPersistent, "ADSSYMBOLFLAG_PERSISTENT"},
	"SymbolFlagBitValue":         {adscodec.SymbolFlagBitValue, "ADSSYMBOLFLAG_BITVALUE"},
	"SymbolFlagReference":        {adscodec.SymbolFlagReference, "ADSSYMBOLFLAG_REFERENCETO"},
	"SymbolFlagTypeGUID":         {adscodec.SymbolFlagTypeGUID, "ADSSYMBOLFLAG_TYPEGUID"},
	"SymbolFlagInterfacePointer": {adscodec.SymbolFlagInterfacePointer, "ADSSYMBOLFLAG_TCCOMIFACEPTR"},
	"SymbolFlagReadOnly":         {adscodec.SymbolFlagReadOnly, "ADSSYMBOLFLAG_READONLY"},
}

// notInHeader matches the constants of the wire format that AdsDef.h does not
// have. docs/STANDARDS.md names their sources.
var notInHeader = regexp.MustCompile(`^(Flag(Response|Command)|GroupTypeByName|Group(Add|Remove)Route|GroupListRoutes|Service\w+|Tag\w+|Status\w+|TypeFlag\w+|SymbolFlagAttributes)$`)

// TestAdsDef compares the constants with the header of Beckhoff. A new constant
// has to be in one of the lists above.
func TestAdsDef(t *testing.T) {
	raw, err := os.ReadFile(adsDef)
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("testdata/beckhoff/README.md")
	if sum := sha256.Sum256(raw); err != nil || !strings.Contains(string(readme), hex.EncodeToString(sum[:])) {
		t.Errorf("AdsDef.h is not the file of the README: %x, %v", sum, err)
	}
	header := headerConstants(t, raw)
	if len(header) < 180 {
		t.Errorf("only %d constants found in the header", len(header))
	}
	for name, c := range headerNames {
		got := reflect.ValueOf(c.value).Uint()
		if want, ok := header[c.header]; !ok || got != want {
			t.Errorf("%s = %#x, %s = %#x (in the header: %v)", name, got, c.header, want, ok)
		}
	}
	for _, name := range wireConstants(t) {
		_, mapped := headerNames[name]
		if mapped == notInHeader.MatchString(name) {
			t.Errorf("%s has to be in headerNames or match notInHeader, and not both", name)
		}
	}
}

// TestAdsDefUpstream compares the copy with the current header of Beckhoff. It
// needs the network, so only the nightly workflow asks for it.
func TestAdsDefUpstream(t *testing.T) {
	url := os.Getenv("ADSDEF_URL")
	if url == "" {
		t.Skip("ADSDEF_URL is not set")
	}
	c := http.Client{Timeout: time.Minute}
	r, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	now, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatal(r.Status, err)
	}
	raw, err := os.ReadFile(adsDef)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range changes(headerConstants(t, raw), headerConstants(t, now)) {
		t.Error(d)
	}
	if t.Failed() {
		t.Log("adscodec/testdata/beckhoff/README.md says what to do")
	}
}

// changes describes the constants that differ.
func changes(old, now map[string]uint64) (out []string) {
	for name, v := range now {
		if o, ok := old[name]; !ok {
			out = append(out, fmt.Sprintf("new: %s = %#x", name, v))
		} else if o != v {
			out = append(out, fmt.Sprintf("changed: %s = %#x, was %#x", name, v, o))
		}
	}
	for name := range old {
		if _, ok := now[name]; !ok {
			out = append(out, "removed: "+name)
		}
	}
	slices.Sort(out)
	return out
}

func TestAdsDefChanges(t *testing.T) {
	old := headerConstants(t, []byte("#define A 1\n#define B (0x02 + \\\n  A) /**< text */\nenum E : uint16_t {\n\tC = 7, // text\n\tD = ((uint32_t)(1 << 5))\n};\n"))
	now := headerConstants(t, []byte("#define A 1\n#define B (0x03 + A)\nenum E { C = 7, E1 = 9 };\n"))
	got := changes(old, now)
	if want := []string{"changed: B = 0x4, was 0x3", "new: E1 = 0x9", "removed: D"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

var (
	comments = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
	defines  = regexp.MustCompile(`(?m)^[ \t]*#define[ \t]+(\w+)[ \t]+(\S[^\n]*)$`)
	enums    = regexp.MustCompile(`(?s)\benum\s+\w+\s*(?::\s*\w+\s*)?\{(.*?)\}`)
	members  = regexp.MustCompile(`(?s)(\w+)\s*=\s*([^,]+)`)
	casts    = regexp.MustCompile(`\(uint(8|16|32)_t\)`)
)

// headerConstants returns the numbers a C header defines, with #define or in an
// enum. Go evaluates them: the operators the header uses are the same.
func headerConstants(t *testing.T, header []byte) map[string]uint64 {
	t.Helper()
	text := strings.ReplaceAll(strings.ReplaceAll(string(header), "\r\n", "\n"), "\\\n", " ")
	text = comments.ReplaceAllString(text, " ")
	found := defines.FindAllStringSubmatch(text, -1)
	for _, e := range enums.FindAllStringSubmatch(text, -1) {
		found = append(found, members.FindAllStringSubmatch(e[1], -1)...)
	}
	var src strings.Builder
	src.WriteString("package header\n")
	for _, d := range found {
		fmt.Fprintf(&src, "const %s = %s\n", d[1], strings.TrimSpace(casts.ReplaceAllString(d[2], "")))
	}
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "AdsDef.h", src.String(), 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := (&types.Config{}).Check("header", set, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]uint64{}
	for _, name := range pkg.Scope().Names() {
		v, ok := constant.Uint64Val(pkg.Scope().Lookup(name).(*types.Const).Val())
		if !ok {
			t.Fatalf("%s is no unsigned number", name)
		}
		out[name] = v
	}
	return out
}

// wireConstants returns the names of the exported constants of this package
// that have a value of the wire format.
func wireConstants(t *testing.T) (names []string) {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	wire := regexp.MustCompile(`^(Cmd|Flag|Group|State|Trans|Code|SymbolFlag|TypeFlag|Service|Tag|Status)[A-Z]`)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, s := range g.Specs {
				for _, id := range s.(*ast.ValueSpec).Names {
					if wire.MatchString(id.Name) {
						names = append(names, id.Name)
					}
				}
			}
		}
	}
	if len(names) < len(headerNames) {
		t.Errorf("only %d constants found in the source", len(names))
	}
	return names
}
