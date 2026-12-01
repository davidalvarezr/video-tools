Feature: Remove audio tracks only
    As a user I want to drop the audio tracks I never listen to from videos I already compressed,
    so that they take less space without encoding their video again.
    With only the French and English DTS audio chosen, and no height or compression, the video
    is copied as it is and only the audio tracks change.

    Scenario: Only the audio changes when no height or compression is chosen
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | eng      | ac3   | 2        |
            | fre      | dts   | 6        |
        And chose to keep only the French and English DTS audio
        When the user runs the program
        Then the program should generate a video file "film_audio.mkv"
        And the output video should have the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | dts   | 6        |
        And the output video should have the same video stream as the source

    Scenario: A video with no audio track to remove is refused
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | ac3   | 2        |
        And chose to keep only the French and English DTS audio
        When the user runs the program
        Then the program should fail saying "no audio track to remove"
