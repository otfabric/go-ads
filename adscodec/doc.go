// SPDX-License-Identifier: MIT

// Package adscodec encodes and decodes ADS: the commands, return codes, symbol
// tables, notifications and values that travel in the data of an AMS frame. It
// does no I/O.
//
// Decoders check every length against the bytes they have before they
// allocate. What they return does not refer to the input, except where the
// documentation says so.
package adscodec
