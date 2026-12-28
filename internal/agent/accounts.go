package agent

import (
	"encoding/json"
	"errors"
	"io"
	"strings"

	"aperture/internal/domain"
)

func cliAccount(args []string, stdin io.Reader) (domain.Command, error) {
	usage := errors.New("use account list PROFILE_ID, account find -, account save PROFILE_ID -, or account remove PROFILE_ID -")
	if len(args) < 2 {
		return domain.Command{}, usage
	}
	command := domain.Command{Type: "account." + args[0], OmitState: true}
	switch args[0] {
	case "list":
		if len(args) != 2 || !accountCLIProfileID(args[1]) {
			return domain.Command{}, usage
		}
		command.ProfileID = args[1]
		return command, nil
	case "find":
		if len(args) != 2 || args[1] != "-" {
			return domain.Command{}, usage
		}
	case "save", "remove":
		if len(args) != 3 || !accountCLIProfileID(args[1]) || args[2] != "-" {
			return domain.Command{}, usage
		}
		command.ProfileID = args[1]
	default:
		return domain.Command{}, usage
	}
	var raw json.RawMessage
	input, err := privateJSONInput(stdin, &raw)
	if err != nil {
		return domain.Command{}, err
	}
	command.Input = input
	decoded, err := domain.DecodeAccountCommandInput(command)
	if err != nil {
		return domain.Command{}, err
	}
	if decoded.Query != "" {
		return domain.Command{}, errors.New("account find requires platform and a username or email")
	}
	return command, nil
}

func accountCLIProfileID(value string) bool {
	return strings.TrimSpace(value) != "" && !strings.HasPrefix(value, "-")
}
