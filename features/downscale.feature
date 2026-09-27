Feature: Video downscaling
  As a user I want to reduce the resolution of a video from the command line,
  and see how far along the task is while it runs.

  Scenario: The user wants to downscale a video with the CLI
    Given the user chose a video "Sample_3_seconds_1080.mp4"
    And set the height to 720
    When the user runs the program
    Then the program should show the percentage of the task
    And the program should generate a video file "Sample_3_seconds_1080_720.mp4"
