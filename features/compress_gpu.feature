Feature: H.265 compression on the GPU
    As a user I want to compress a video to H.265 with my NVIDIA GPU (NVENC),
    so that it takes less space and the encoding stays fast.
    Without --cq, ffmpeg's default NVENC settings are used; --cq sets a constant quality (lower is better).
    With --height, the video is downscaled in the same encode.
    Scenarios are skipped when no NVENC-capable GPU is available.

    Scenario: The user compresses a video with the GPU
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And chose to compress it with the GPU
        When the user runs the program
        Then the program should show the percentage of the task
        And the program should generate a video file "Sample_3_seconds_1080_h265.mp4"
        And the output video should be encoded in H.265 by the GPU
        And the output video should keep the height of the source
        And the output video should be smaller than the source

    Scenario: The compressed video is bigger than the source
        Given the user chose a video "Sample_3_seconds_1080_x265_crf22.mp4"
        And chose to compress it with the GPU
        And set the constant quality to 18
        When the user runs the program
        Then the program should generate a video file "Sample_3_seconds_1080_x265_crf22_h265.mp4"
        And the output video should be bigger than the source
        And the program should warn that the output is bigger than the source
        And the program should advise a --cq higher than 18

    Scenario: The user downscales and compresses a video with the GPU at the same time
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        And chose to compress it with the GPU
        When the user runs the program
        Then the program should show the percentage of the task
        And the program should generate a video file "Sample_3_seconds_1080_720_h265.mp4"
        And the output video should be encoded in H.265 by the GPU
        And the output video should be smaller than the source

    Scenario: A video not bigger than the chosen height is compressed without resizing
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 1080
        And chose to compress it with the GPU
        When the user runs the program
        Then the program should say that the video is not resized
        And the program should generate a video file "Sample_3_seconds_1080_h265.mp4"
        And the output video should be encoded in H.265 by the GPU
        And the output video should keep the height of the source
