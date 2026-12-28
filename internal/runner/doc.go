// Package runner keeps the working folders of agent runs on one machine: each run's temporary folder, and ending the
// processes left working in it. It knows nothing about stations, factories, outcomes, the database or GitHub; a run is
// only its number.
package runner
