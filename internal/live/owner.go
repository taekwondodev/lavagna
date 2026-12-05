package live

type relayOwner struct {
	PID     int
	Started string
}

func findRelayOwner() (relayOwner, error) {
	pid, err := ownerPID()
	if err != nil {
		return relayOwner{}, err
	}
	started, err := processStart(pid)
	return relayOwner{PID: pid, Started: started}, err
}
