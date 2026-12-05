// Package client exposes the language-organized entry point for FPL applications.
package client

import (
	provider "github.com/future-props-lab/fpl-core/client"
)

type (
	Client             = provider.Client
	Credentials        = provider.Credentials
	Directory          = provider.Directory
	DirectoryAccount   = provider.DirectoryAccount
	DirectoryCaller    = provider.DirectoryCaller
	Error              = provider.Error
	Health             = provider.Health
	QueuedCancellation = provider.QueuedCancellation
	ResourceChunk      = provider.ResourceChunk
	Session            = provider.Session
	UploadProgress     = provider.UploadProgress
)

func New(origin, application, credential string) (*Client, error) {
	return provider.New(origin, application, credential)
}
