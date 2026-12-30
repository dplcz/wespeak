package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/protocol"
	"ts3client/storage"
	"ts3client/voice/audio"
	"ts3client/voice/btaudio"
)

// TestMyGoBindingContractAndZeroInternalTypeLeak enforces via reflection that:
// 1. All bindable services ONLY export methods matching func(context.Context, ReqStruct) (RespStruct, error).
// 2. Every Request, Response, and concrete Event Payload struct contains ONLY JSON-serializable types,
//    ZERO internal package types (client/book/protocol/storage/transport/voice/internal),
//    ZERO time.Duration fields, and explicit camelCase JSON tags.
// 3. Every DTO and Event payload cleanly round-trips through encoding/json.
func TestMyGoBindingContractAndZeroInternalTypeLeak(t *testing.T) {
	ctxType := reflect.TypeOf((*context.Context)(nil)).Elem()
	errType := reflect.TypeOf((*error)(nil)).Elem()
	timeType := reflect.TypeOf(time.Time{})
	durationType := reflect.TypeOf(time.Duration(0))

	forbiddenPkgs := []string{
		"ts3client/book",
		"ts3client/client",
		"ts3client/protocol",
		"ts3client/storage",
		"ts3client/transport",
		"ts3client/voice",
		"ts3client/internal",
	}

	visited := map[reflect.Type]bool{}
	var validateType func(path string, typ reflect.Type)
	validateType = func(path string, typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
			typ = typ.Elem()
		}
		if typ == durationType {
			t.Errorf("%s uses time.Duration (must use explicit *Ms/*Sec integer/float in JSON DTOs)", path)
			return
		}
		if typ == timeType {
			return
		}

		pkg := typ.PkgPath()
		for _, bad := range forbiddenPkgs {
			if pkg == bad || strings.HasPrefix(pkg, bad+"/") {
				t.Errorf("%s leaks internal package type %s.%s", path, pkg, typ.Name())
				return
			}
		}

		switch typ.Kind() {
		case reflect.Chan, reflect.Func, reflect.UnsafePointer, reflect.Complex64, reflect.Complex128:
			t.Errorf("%s contains non-JSON-serializable kind %s (%s)", path, typ.Kind(), typ)
			return
		case reflect.Interface:
			t.Errorf("%s uses interface type %s (mygo bindings require concrete JSON structs)", path, typ)
			return
		case reflect.Map:
			if typ.Key().Kind() != reflect.String {
				t.Errorf("%s uses non-string map key %s", path, typ.Key())
			}
			validateType(path+"[value]", typ.Elem())
			return
		case reflect.Struct:
			if visited[typ] {
				return
			}
			visited[typ] = true

			for i := 0; i < typ.NumField(); i++ {
				f := typ.Field(i)
				if !f.IsExported() {
					t.Errorf("%s.%s is unexported on a DTO struct", path, f.Name)
					continue
				}
				tag := f.Tag.Get("json")
				if tag == "" || tag == "-" {
					t.Errorf("%s.%s missing explicit json tag (got %q)", path, f.Name, tag)
				} else {
					jsonName := strings.Split(tag, ",")[0]
					if strings.Contains(jsonName, "_") {
						t.Errorf("%s.%s json tag %q must be camelCase, not snake_case", path, f.Name, jsonName)
					}
				}
				validateType(path+"."+f.Name, f.Type)
			}
		}
	}

	services := []any{
		&ConnectionService{},
		&ChannelService{},
		&ChatService{},
		&VoiceService{},
		&IdentityService{},
		&BookmarkService{},
		&AudioDeviceService{},
		&BluetoothAudioService{},
		&VLANService{},
		&ScreenShareService{},
		&UpdateService{},
	}

	totalMethods := 0
	for _, svc := range services {
		svcType := reflect.TypeOf(svc)
		if svcType.NumMethod() == 0 {
			t.Errorf("%s exports zero methods", svcType)
		}
		for i := 0; i < svcType.NumMethod(); i++ {
			m := svcType.Method(i)
			totalMethods++
			mt := m.Type
			sigPath := svcType.Elem().Name() + "." + m.Name

			// Receiver + ctx + req => NumIn == 3; (resp, error) => NumOut == 2.
			if mt.NumIn() != 3 || mt.In(1) != ctxType || mt.In(2).Kind() != reflect.Struct {
				t.Errorf("%s has invalid input signature %s (want (context.Context, ReqStruct))", sigPath, mt)
				continue
			}
			if mt.NumOut() != 2 || mt.Out(0).Kind() != reflect.Struct || !mt.Out(1).Implements(errType) {
				t.Errorf("%s has invalid output signature %s (want (RespStruct, error))", sigPath, mt)
				continue
			}

			reqType := mt.In(2)
			respType := mt.Out(0)
			validateType(sigPath+".Req("+reqType.Name()+")", reqType)
			validateType(sigPath+".Resp("+respType.Name()+")", respType)

			// Verify JSON round-trip on zero values.
			for _, pair := range []struct {
				label string
				rt    reflect.Type
			}{{"req", reqType}, {"resp", respType}} {
				inst := reflect.New(pair.rt).Interface()
				raw, err := json.Marshal(inst)
				if err != nil {
					t.Errorf("%s %s json.Marshal failed: %v", sigPath, pair.label, err)
					continue
				}
				dst := reflect.New(pair.rt).Interface()
				if err := json.Unmarshal(raw, dst); err != nil {
					t.Errorf("%s %s json.Unmarshal failed: %v (raw=%s)", sigPath, pair.label, err, string(raw))
				}
			}
		}
	}
	if totalMethods < 35 {
		t.Fatalf("expected >= 35 exported service methods across bindable services, got %d", totalMethods)
	}

	// Validate all concrete event payload structs as well.
	eventPayloads := []any{
		ConnectionStateChangedEvent{},
		ReadyEvent{},
		DisconnectedEvent{},
		ReconnectingEvent{},
		ServerUpdatedEvent{},
		ServerGroupsUpdatedEvent{},
		ChannelGroupsUpdatedEvent{},
		ChannelTreeSnapshotEvent{},
		ChannelAddedEvent{},
		ChannelUpdatedEvent{},
		ChannelMovedEvent{},
		ChannelRemovedEvent{},
		ChannelSubscriptionChangedEvent{},
		ClientEnteredEvent{},
		ClientLeftEvent{},
		ClientMovedEvent{},
		ClientUpdatedEvent{},
		TextMessageEvent{},
		PokeEvent{},
		ChatComposingEvent{},
		ChatClosedEvent{},
		ClientTalkingChangedEvent{},
		AudioLevelEvent{},
		VoiceDeviceEvent{},
		BluetoothAudioStateChangedEvent{},
		VLANStateChangedEvent{},
		ScreenShareStateChangedEvent{},
		IdentityMiningProgressEvent{},
		UpdateProgressEvent{},
	}
	for _, ev := range eventPayloads {
		et := reflect.TypeOf(ev)
		validateType("Event("+et.Name()+")", et)
		raw, err := json.Marshal(ev)
		if err != nil {
			t.Errorf("event %s json.Marshal failed: %v", et.Name(), err)
			continue
		}
		dst := reflect.New(et).Interface()
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Errorf("event %s json.Unmarshal failed: %v", et.Name(), err)
		}
	}
}

func TestUnifiedErrorCodeMappingAndFloodRetryHint(t *testing.T) {
	floodErr := &protocol.TS3Error{
		Code:         protocol.ErrClientIsFlooding,
		Message:      "client is flooding",
		ExtraMessage: "you may retry in 2 seconds",
	}
	mapped := mapError(floodErr)
	var se *Error
	if !errors.As(mapped, &se) {
		t.Fatalf("expected *service.Error, got %T", mapped)
	}
	if se.Code != ErrCodeTS3Flooding || se.TS3Code != uint16(protocol.ErrClientIsFlooding) || se.RetryAfterMs != 2000 {
		t.Fatalf("unexpected flood mapping: %+v", se)
	}
	if !strings.HasPrefix(se.Error(), "[TS3_FLOODING]") || !strings.Contains(se.Error(), "retry_after_ms=2000") {
		t.Fatalf("unexpected Error() string: %q", se.Error())
	}
	if !errors.Is(mapped, protocol.ErrClientIsFlooding) {
		t.Fatal("expected mapped error to unwrap to protocol.ErrClientIsFlooding")
	}

	floodMs := &protocol.TS3Error{
		Code:         protocol.ErrClientIsFlooding,
		Message:      "client is flooding",
		ExtraMessage: "retry in 350 ms",
	}
	var seMs *Error
	_ = errors.As(mapError(floodMs), &seMs)
	if seMs.RetryAfterMs != 350 {
		t.Fatalf("expected 350ms retry hint, got %d", seMs.RetryAfterMs)
	}

	cases := []struct {
		name string
		in   error
		want ErrorCode
	}{
		{"perm", &protocol.TS3Error{Code: protocol.ErrPermissionsClientInsufficient, Message: "denied"}, ErrCodeTS3PermissionDenied},
		{"bad_pw", &protocol.TS3Error{Code: protocol.ErrChannelInvalidPassword, Message: "bad pw"}, ErrCodeTS3InvalidPassword},
		{"bad_privkey", &protocol.TS3Error{Code: protocol.ErrPrivilegeKeyInvalid, Message: "invalid privilege key"}, ErrCodeTS3InvalidPrivilegeKey},
		{"bad_cid", &protocol.TS3Error{Code: protocol.ErrChannelInvalidId, Message: "no ch"}, ErrCodeNotFound},
		{"nick_inuse", &protocol.TS3Error{Code: protocol.ErrClientNicknameInuse, Message: "in use"}, ErrCodeAlreadyExists},
		{"param_size", &protocol.TS3Error{Code: protocol.ErrParameterInvalidSize, Message: "size"}, ErrCodeInvalidArgument},
		{"not_connected", client.ErrNotConnected, ErrCodeNotConnected},
		{"already_connected", client.ErrAlreadyConnected, ErrCodeAlreadyConnected},
		{"storage_not_found", storage.ErrNotFound, ErrCodeNotFound},
		{"storage_exists", storage.ErrAlreadyExists, ErrCodeAlreadyExists},
		{"storage_arg", storage.ErrInvalidArgument, ErrCodeInvalidArgument},
		{"audio_invalidated", audio.ErrDeviceInvalidated, ErrCodeAudioUnavailable},
		{"microphone_permission", audio.ErrMicrophonePermission, ErrCodeMicrophonePermission},
		{"bt_not_found", btaudio.ErrDeviceNotFound, ErrCodeNotFound},
		{"bt_timeout", btaudio.ErrOpenTimedOut, ErrCodeTimeout},
		{"bt_unsupported", btaudio.ErrUnsupported, ErrCodeBluetoothUnavailable},
		{"bt_denied", btaudio.ErrOpenDenied, ErrCodeBluetoothUnavailable},
		{"canceled", context.Canceled, ErrCodeCanceled},
		{"timeout", context.DeadlineExceeded, ErrCodeTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CodeOf(mapError(tc.in))
			if got != tc.want {
				t.Fatalf("CodeOf(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
