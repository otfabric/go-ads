// SPDX-License-Identifier: MIT

// Package ads is the root of go-ads, a pure Go implementation of the ADS
// protocol that Beckhoff TwinCAT devices speak. It has no code of its own:
//
//   - package client talks to devices
//   - package transaction hands values to a PLC program that applies all or none
//   - package server is a device
//   - package discovery finds devices and adds routes to them, over UDP
//   - package adscodec has the data of the ADS commands
//   - package ams has the addresses and the header of an AMS frame
package ads
