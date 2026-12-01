Feature: Web app
    As a user I want to pick videos by their full path in a local web page,
    queue them, and follow the progress of each one.
    The web app offers the same features as the CLI, and can also replace the original
    when the new video is smaller. The suffix is off by default, and ignored when replacing.
    Pausing freezes the current video and holds the queue; stopping cancels the current video and the waiting ones.
    The web app only reaches the files of the folder it serves.
    Searching ignores case and accents, and finds names that contain every word of the search.

    Scenario: The user queues a downscale in the web app
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        And the web app serves the work folder
        When the user adds the video to the queue in the web app
        Then the web app should show the percentage of the video
        And the queue should show the video as done
        And the program should generate a video file "Sample_3_seconds_1080_720.mp4"

    Scenario: The original is replaced by the smaller new video
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        And chose to replace the original
        And the web app serves the work folder
        When the user adds the video to the queue in the web app
        Then the queue should show the video as done
        And the original video should be replaced by a video 720 pixels high
        And the work folder should only contain the original video

    Scenario: The original is kept when the new video is bigger
        Given the user chose a video "Sample_3_seconds_1080_x265_crf22.mp4"
        And chose to compress it with the GPU
        And set the constant quality to 18
        And chose to replace the original
        And the web app serves the work folder
        When the user adds the video to the queue in the web app
        Then the queue should show that the original was kept
        And the original video should be unchanged
        And the work folder should only contain the original video

    Scenario: Replacing the original ignores the suffix
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        And chose to add the suffix "_gen"
        And chose to replace the original
        And the web app serves the work folder
        When the user adds the video to the queue in the web app
        Then the queue should show the video as done
        And the original video should be replaced by a video 720 pixels high
        And the work folder should only contain the original video

    Scenario: The user pauses and resumes the queue
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        And the web app serves the work folder
        When the user pauses the queue in the web app
        And the user adds the video to the queue in the web app without waiting
        Then the video should stay queued while the queue is paused
        When the user resumes the queue in the web app
        Then the queue should show the video as done
        And the program should generate a video file "Sample_3_seconds_1080_720.mp4"

    Scenario: The user stops the queue
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And set the height to 720
        And the web app serves the work folder
        When the user pauses the queue in the web app
        And the user adds the video to the queue in the web app without waiting
        And the user stops the queue in the web app
        Then the queue should show the video as stopped
        And the queue should not be paused
        And the work folder should only contain the original video

    Scenario: The user browses the served folder
        Given the user chose a video "Sample_3_seconds_1080.mp4" in the folder "Trip"
        And the web app serves the work folder
        When the user opens the web app
        Then the web app should list the folder "Trip"
        When the user opens the folder "Trip" in the web app
        Then the web app should list the video "Sample_3_seconds_1080.mp4" with its full path

    Scenario: The user searches the served folder
        Given the user chose a video "Sample_3_seconds_1080.mp4" in the folder "Movies/The Lighthouse Keeper (2019)"
        And the web app serves the work folder
        When the user searches "KEEPER lighthouse" in the web app
        Then the web app should find the folder "The Lighthouse Keeper (2019)"
        When the user searches "sample seconds" in the web app
        Then the web app should find the video "Sample_3_seconds_1080.mp4" with its full path

    Scenario Outline: The web app refuses to open a folder outside the served folder
        Given the web app serves the work folder
        When the user opens the folder "<path>" in the web app
        Then the web app should refuse it because it is outside the served folder

        Examples:
            | path |
            | /etc |
            | ..   |

    Scenario Outline: The web app refuses to queue a video outside the served folder
        Given the web app serves the work folder
        When the user adds the path "<path>" to the queue in the web app
        Then the queue should show the path as failed because it is outside the served folder

        Examples:
            | path           |
            | /etc/passwd    |
            | ../outside.mp4 |
