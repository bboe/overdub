package device

func Reboot() error {
	if err := refuseSealed(); err != nil {
		return err
	}
	return setProp("sys.powerctl", "reboot")
}
