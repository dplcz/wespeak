package service

import (
	"testing"

	"ts3client/book"
	"ts3client/protocol"
)

func TestToClientDTOMapsMovePermissionHint(t *testing.T) {
	cl := &book.Client{Id: 20, Name: "Alice"}
	if got := toClientDTO(cl); got.CanMove != nil {
		t.Fatalf("expected nil CanMove when server sent no hints, got %v", *got.CanMove)
	}

	none := protocol.ClientPermissionHint(0)
	cl.PermissionHints = &none
	if got := toClientDTO(cl); got.CanMove == nil || *got.CanMove {
		t.Fatalf("expected CanMove=false when MoveClient hint bit is absent, got %v", got.CanMove)
	}

	move := protocol.ClientPermissionHintMoveClient | protocol.ClientPermissionHintPoke
	cl.PermissionHints = &move
	if got := toClientDTO(cl); got.CanMove == nil || !*got.CanMove {
		t.Fatalf("expected CanMove=true when MoveClient hint bit is present, got %v", got.CanMove)
	}
}
