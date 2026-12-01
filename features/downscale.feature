Feature: Video downscaling
    As a user I want to reduce the resolution of a video from the command line,
    and see how far along the task is while it runs.
    Without extra arguments, the output keeps the codec and the quality of the source.
    The generated file is named after the source and the height, plus an optional suffix.

    Scenario: The user wants to downscale a video with the CLI
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        When the user runs the program
        Then the program should show the percentage of the task
        And the program should generate a video file "Sample_3_seconds_1080_720.mp4"
        And the output video should use the same codec as the source

    # Fixture: ffmpeg -i Sample_3_seconds_1080.mp4 -c:v libx265 -crf 22 Sample_3_seconds_1080_x265_crf22.mp4
    Scenario: The downscaled video keeps the quality of the source
        Given the user chose a video "Sample_3_seconds_1080_x265_crf22.mp4"
        And set the height to 720
        When the user runs the program
        Then the program should generate a video file "Sample_3_seconds_1080_x265_crf22_720.mp4"
        And the output video should use the same codec as the source
        And the output video should be encoded with a CRF of 22

    Scenario: The user chooses the suffix of the generated file
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        And set the environment variable "VIDTOOL_SUFFIX" to "_gen"
        When the user runs the program
        Then the program should generate a video file "Sample_3_seconds_1080_720_gen.mp4"

    Scenario: The downscaled video keeps the subtitles of the source
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And the video has a subtitle track
        And set the height to 720
        When the user runs the program
        Then the program should generate a video file "Sample_3_seconds_1080_720.mp4"
        And the output video should keep the subtitle tracks of the source

    Scenario: The downscaled video keeps HDR10
        Given the user has a "HDR10" video "hdr_1080.mp4" made from "Sample_3_seconds_1080.mp4"
        And set the height to 720
        When the user runs the program
        Then the program should generate a video file "hdr_1080_720.mp4"
        And the output video should keep HDR10 in 10 bits
