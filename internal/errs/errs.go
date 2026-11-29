package errs

import "errors"

var (
	ErrDockerDaemon            = errors.New("docker daemon is not running or is unreachable")
	ErrImageNotFound           = errors.New("image not found in local docker daemon")
	ErrUnknownDeployer         = errors.New("unknown deployer")
	ErrUnknownUpdatePolicy     = errors.New("unknown update_policy")
	ErrEmptyYamlFile           = errors.New("Yaml file is empty")
	ErrKeyNotFound             = errors.New("Key not found")
	ErrServiceNotFound         = errors.New("Service not found")
	ErrNotMappingNode          = errors.New("Can't find a mapping node")
	ErrInvalidImageNode        = errors.New("Invalid image node")
	ErrEmptyImage              = errors.New("Empty image")
	ErrDigestImageNotSupported = errors.New("Image digest not supported")
	ErrEmptyTag                = errors.New("Empty tag")
	ErrRollBackFailed          = errors.New("Rollback failed")
	ErrCantGetContainerId      = errors.New("Can'not get container id")
)
