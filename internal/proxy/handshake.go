package proxy

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

const (
	clientLongPassword                = 0x00000001
	clientConnectWithDB               = 0x00000008
	clientProtocol41                  = 0x00000200
	clientSecureConnection            = 0x00008000
	clientPluginAuth                  = 0x00080000
	clientConnectAttrs                = 0x00100000
	clientPluginAuthLenencData        = 0x00200000
	mysqlErrUnknownBranch      uint16 = 1049
	mysqlErrAccessDenied       uint16 = 1045
	mysqlErrTooManyUsers       uint16 = 1203
	mysqlErrServerShutdown     uint16 = 1053
	mysqlErrUnknownError       uint16 = 1105
)

func buildGreetingPacket(connectionID uint32) []byte {
	capabilities := uint32(clientLongPassword | clientConnectWithDB | clientProtocol41 | clientSecureConnection | clientPluginAuth)
	authPluginData := []byte("mitosis-auth-token-1234")

	payload := make([]byte, 0, 128)
	payload = append(payload, 0x0a)
	payload = append(payload, []byte("8.0.36-mitosis-proxy")...)
	payload = append(payload, 0x00)

	connectionIDBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(connectionIDBuf, connectionID)
	payload = append(payload, connectionIDBuf...)

	payload = append(payload, authPluginData[:8]...)
	payload = append(payload, 0x00)

	capBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(capBuf, capabilities)
	payload = append(payload, capBuf[:2]...)
	payload = append(payload, 0x21) // utf8_general_ci
	payload = append(payload, 0x02, 0x00)
	payload = append(payload, capBuf[2:]...)
	payload = append(payload, byte(len(authPluginData)))
	payload = append(payload, bytes.Repeat([]byte{0x00}, 10)...)
	payload = append(payload, authPluginData[8:]...)
	payload = append(payload, 0x00)
	payload = append(payload, []byte("mysql_native_password")...)
	payload = append(payload, 0x00)

	return makePacket(0, payload)
}

func readPacket(r io.Reader) ([]byte, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}

	length := int(uint32(header[0]) | uint32(header[1])<<8 | uint32(header[2])<<16)
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}

	packet := make([]byte, 0, 4+length)
	packet = append(packet, header...)
	packet = append(packet, payload...)
	return packet, nil
}

func makePacket(seq byte, payload []byte) []byte {
	packet := make([]byte, 4, 4+len(payload))
	packet[0] = byte(len(payload))
	packet[1] = byte(len(payload) >> 8)
	packet[2] = byte(len(payload) >> 16)
	packet[3] = seq
	packet = append(packet, payload...)
	return packet
}

func parseHandshakeResponse(packet []byte, routingMode string) (baseUser, branch string, rewritten []byte, err error) {
	if routingMode == "" {
		routingMode = "user"
	}
	if routingMode != "user" {
		return "", "", nil, fmt.Errorf("unsupported routing mode %q", routingMode)
	}
	if len(packet) < 4+32 {
		return "", "", nil, fmt.Errorf("handshake response too short")
	}

	payload := packet[4:]
	rawUsername, usernameOffset, usernameEnd, err := usernameFromHandshakePacket(packet)
	if err != nil {
		return "", "", nil, err
	}

	baseUser, branch, err = parseUserRouting(rawUsername)
	if err != nil {
		return "", "", nil, err
	}

	rewrittenPayload := make([]byte, 0, len(payload))
	rewrittenPayload = append(rewrittenPayload, payload[:usernameOffset]...)
	rewrittenPayload = append(rewrittenPayload, []byte(baseUser)...)
	rewrittenPayload = append(rewrittenPayload, 0x00)
	rewrittenPayload = append(rewrittenPayload, payload[usernameEnd+1:]...)

	rewritten = makePacket(packet[3], rewrittenPayload)
	return baseUser, branch, rewritten, nil
}

func usernameFromHandshakePacket(packet []byte) (username string, usernameOffset int, usernameEnd int, err error) {
	if len(packet) < 4+32 {
		return "", 0, 0, fmt.Errorf("handshake response too short")
	}

	payload := packet[4:]
	usernameOffset = 32
	usernameTerminator := bytes.IndexByte(payload[usernameOffset:], 0x00)
	if usernameTerminator < 0 {
		return "", 0, 0, fmt.Errorf("handshake response missing username terminator")
	}
	usernameEnd = usernameOffset + usernameTerminator
	return string(payload[usernameOffset:usernameEnd]), usernameOffset, usernameEnd, nil
}

func parseUserRouting(username string) (baseUser, branch string, err error) {
	baseUser, branch, found := strings.Cut(username, "__")
	if !found || baseUser == "" || branch == "" {
		return "", "", fmt.Errorf("username must be in user__branch format")
	}
	return baseUser, branch, nil
}

func errPacket(seq byte, code uint16, message string) []byte {
	payload := make([]byte, 0, 16+len(message))
	payload = append(payload, 0xff)
	payload = append(payload, byte(code), byte(code>>8))
	payload = append(payload, '#')
	payload = append(payload, []byte("HY000")...)
	payload = append(payload, []byte(message)...)
	return makePacket(seq, payload)
}
