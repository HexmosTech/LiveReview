package cmd

import (
	"fmt"
	"github.com/livereview/internal/secretbox"
	"os"
	"slices"
	"strconv"

	"github.com/livereview/internal/api"
	"github.com/urfave/cli/v2"
)

// GetVersionInfo returns version information from main package variables
// These variables should be set by main package
var (
	Version   = "development"
	BuildTime = "unknown"
	GitCommit = "unknown"
)

// APICommand returns the CLI command for starting the API server
func APICommand(openapiSpec string) *cli.Command {
	return &cli.Command{
		Name:  "api",
		Usage: "Start the LiveReview API server",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "env-file",
				Usage: "Path to .env file to load (overwrites existing variables)",
			},
			&cli.IntFlag{
				Name:    "port",
				Aliases: []string{"p"},
				Usage:   "Port for the API server",
				Value:   8888,
			},
			&cli.StringFlag{
				Name:    "set-admin-password",
				Aliases: []string{"set-password"},
				Usage:   "Set the admin password for the instance",
			},
			&cli.BoolFlag{
				Name:    "force",
				Aliases: []string{"f"},
				Usage:   "Force the password operation even if a password is already set",
			},
			&cli.StringFlag{
				Name:    "reset-admin-password-old",
				Aliases: []string{"old-password"},
				Usage:   "The current admin password (used with --reset-admin-password-new)",
			},
			&cli.StringFlag{
				Name:    "reset-admin-password-new",
				Aliases: []string{"new-password"},
				Usage:   "The new admin password (used with --reset-admin-password-old)",
			},
			&cli.StringFlag{
				Name:    "verify-admin-password",
				Aliases: []string{"verify-password"},
				Usage:   "Verify if the provided admin password is correct",
			},
			&cli.StringFlag{
				Name:    "check-admin-password-status",
				Aliases: []string{"check-password"},
				Usage:   "Check if an admin password has been set",
			},
			&cli.BoolFlag{
				Name:  "get-prod-url",
				Usage: "Get the production URL for LiveReview",
			},
			&cli.StringFlag{
				Name:  "set-prod-url",
				Usage: "Set the production URL for LiveReview",
			},
		},
		Action: func(c *cli.Context) error {
			if envFile := c.String("env-file"); envFile != "" {
				if err := LoadEnvFile(envFile); err != nil {
					return fmt.Errorf("failed to load env file %s: %w", envFile, err)
				}
				fmt.Printf("Loaded environment from %s\n", envFile)
			}

			// Run configuration sanity check
			configResult := CheckRequiredConfig(IsCloudModeEnabled())
			PrintConfigCheck(configResult)
			if slices.Contains(configResult.Missing, "ENCRYPTION_KEY") {
				fmt.Printf("\n%s\n\n", secretbox.SetupHelp)
			}
			if len(configResult.Missing) > 0 {
				return fmt.Errorf("missing required configuration: %v", configResult.Missing)
			}

			port := c.Int("port")

			// Check for environment variable override
			if envPort := os.Getenv("LIVEREVIEW_BACKEND_PORT"); envPort != "" {
				if parsedPort, err := strconv.Atoi(envPort); err == nil {
					port = parsedPort
					fmt.Printf("Using backend port from LIVEREVIEW_BACKEND_PORT: %d\n", port)
				}
			} else if envPort := os.Getenv("BACKEND_PORT"); envPort != "" {
				// Legacy support for existing deployments
				if parsedPort, err := strconv.Atoi(envPort); err == nil {
					port = parsedPort
					fmt.Printf("Using backend port from BACKEND_PORT (legacy): %d\n", port)
				}
			}

			// Create version info from global variables
			versionInfo := &api.VersionInfo{
				Version:   Version,
				GitCommit: GitCommit,
				BuildTime: BuildTime,
				Dirty:     false, // This will be set properly during build
			}

			// Create server instance
			server, err := api.NewServer(port, versionInfo)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error initializing server: %v\n", err)
				return err
			}
			server.SetOpenAPISpec(openapiSpec)

			// Handle set admin password
			if password := c.String("set-admin-password"); password != "" {
				force := c.Bool("force")
				if force {
					fmt.Println("Setting admin password (with force)...")
				} else {
					fmt.Println("Setting admin password...")
				}

				if err := server.SetAdminPasswordDirectly(password, force); err != nil {
					fmt.Fprintf(os.Stderr, "Error setting admin password: %v\n", err)
					return err
				}
				fmt.Println("Admin password set successfully.")
				return nil
			}

			// Handle reset admin password
			oldPassword := c.String("reset-admin-password-old")
			newPassword := c.String("reset-admin-password-new")

			if oldPassword != "" || newPassword != "" {
				// Validate both old and new passwords are provided
				if oldPassword == "" {
					fmt.Fprintf(os.Stderr, "Error: --reset-admin-password-old is required when resetting password\n")
					return fmt.Errorf("missing old password")
				}
				if newPassword == "" {
					fmt.Fprintf(os.Stderr, "Error: --reset-admin-password-new is required when resetting password\n")
					return fmt.Errorf("missing new password")
				}

				fmt.Println("Resetting admin password...")
				if err := server.ResetAdminPasswordDirectly(oldPassword, newPassword); err != nil {
					fmt.Fprintf(os.Stderr, "Error resetting admin password: %v\n", err)
					return err
				}
				fmt.Println("Admin password reset successfully.")
				return nil
			}

			// Handle verify admin password
			if password := c.String("verify-admin-password"); password != "" {
				fmt.Println("Verifying admin password...")
				valid, err := server.VerifyAdminPasswordDirectly(password)
				if err != nil {
					// Just return the error, don't print it
					return err
				}

				if valid {
					fmt.Println("Password is valid.")
				} else {
					// Just return the error, don't print it
					return fmt.Errorf("invalid password")
				}
				return nil
			}

			// Handle check admin password status
			if c.Bool("check-admin-password-status") {
				fmt.Println("Checking if admin password is set...")
				isSet, err := server.CheckAdminPasswordStatusDirectly()
				if err != nil {
					fmt.Fprintf(os.Stderr, "Error checking password status: %v\n", err)
					return err
				}

				if isSet {
					fmt.Println("Admin password is set.")
				} else {
					fmt.Println("No admin password has been set yet.")
				}
				return nil
			}

			// Handle get production URL
			if c.Bool("get-prod-url") {
				fmt.Println("Getting production URL...")
				url, err := server.GetProductionURLDirectly()
				if err != nil {
					fmt.Fprintf(os.Stderr, "Error getting production URL: %v\n", err)
					return err
				}
				fmt.Printf("Production URL: %s\n", url)
				return nil
			}

			// Handle set production URL
			if url := c.String("set-prod-url"); url != "" {
				fmt.Println("Setting production URL...")
				if err := server.UpdateProductionURLDirectly(url); err != nil {
					fmt.Fprintf(os.Stderr, "Error setting production URL: %v\n", err)
					return err
				}
				fmt.Println("Production URL set successfully.")
				return nil
			}

			// Start the API server if no password management flags were used
			fmt.Printf("Starting LiveReview API server on port %d...\n", port)
			return server.Start()
		},
	}
}
