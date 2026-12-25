package main

// The phone channel's cryptography lives in internal/channel, which the sending
// program (cmd/burrow-send) uses too. These are the names the rest of this package
// knows it by.

import "burrow/internal/channel"

const (
	chVersion = channel.Version
	chIDLen   = channel.IDLen
	chNonce   = channel.NonceLen
	chMAC     = channel.MACLen
	chX       = channel.XLen
	chEK      = channel.EKLen
	chCT      = channel.CTLen
	chSegMax  = channel.SegMax
	chTag     = channel.TagLen
	chLast    = channel.Last
)

var (
	errChFrame     = channel.ErrFrame
	errChAuth      = channel.ErrAuth
	errChTruncated = channel.ErrTruncated
	errChReplay    = channel.ErrReplay

	chKey        = channel.Key
	chExpand     = channel.Expand
	chMac        = channel.Mac
	chSeal       = channel.Seal
	chOpen       = channel.Open
	chPRK        = channel.PRK
	kemReply     = channel.KemReply
	newKemPair   = channel.NewKemPair
	newSegWriter = channel.NewWriter
	newSegReader = channel.NewReader
	readFrame    = channel.ReadFrame
	writeFrame   = channel.WriteFrame
)

type segWriter = channel.Writer
